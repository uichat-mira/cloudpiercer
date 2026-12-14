//go:build rel019fixture && (linux || darwin)

package ptytest

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
	"golang.org/x/sys/unix"
)

type peer struct {
	record *outputlog.Record
	master *os.File
	stop   context.CancelCauseFunc
	done   chan struct{}

	// Published together by closing done after the wait, drain and close.
	code  int
	cause error
	fail  error
}

// Admission precedes PTY allocation and launch. There is no caller-selected
// executable, argument, environment, working directory or process identifier.
func startPeer(t *testing.T, records *outputlog.Collection) (*peer, error) {
	t.Helper()
	record, err := records.Open()
	if err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			record.Close()
		}
	}()
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir := t.TempDir()
	control, lifetime, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer control.Close()
	safety, disarm := context.WithTimeout(context.Background(), 18*time.Second)
	cmd := exec.CommandContext(safety, exe)
	cmd.Env = []string{role + "=peer"}
	cmd.Dir = dir
	cmd.ExtraFiles = []*os.File{control}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: rows, Cols: cols})
	if err != nil {
		disarm()
		lifetime.Close()
		return nil, err
	}
	started = true
	ctx, stop := context.WithCancelCause(t.Context())
	p := &peer{record: record, master: master, stop: stop, done: make(chan struct{})}
	t.Cleanup(func() {
		stop(context.Canceled)
		<-p.done
		if p.fail != nil {
			t.Errorf("fixture cleanup: %v", p.fail)
		}
	})
	drained := make(chan error, 1)
	go func() {
		err := p.capture()
		if err != nil {
			stop(err)
		}
		drained <- err
	}()
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	go func() {
		defer close(p.done)
		defer disarm()
		var waitErr, pipeErr error
		select {
		case <-ctx.Done():
			// The peer, not the test runner, owns and reaps the leaf.
			pipeErr = lifetime.Close()
			waitErr = <-waited
		case waitErr = <-waited:
			pipeErr = lifetime.Close()
		}
		at := time.Now()
		readErr := <-drained
		closeErr := master.Close()
		p.fail = errors.Join(pipeErr, readErr, closeErr)
		if cmd.ProcessState == nil || !cmd.ProcessState.Exited() {
			p.fail = errors.Join(p.fail, waitErr, errors.New("missing normal fixture exit"))
			record.Close()
			return
		}
		p.code = cmd.ProcessState.ExitCode()
		if p.code == canceledExit && ctx.Err() != nil {
			p.cause = context.Cause(ctx)
		} else if waitErr != nil {
			p.fail = errors.Join(p.fail, fmt.Errorf("peer exit %d: %w", p.code, waitErr))
		}
		p.fail = errors.Join(p.fail, record.RecordExit(at, p.code))
	}()
	return p, nil
}

// The fixture emits at most five newline-terminated UTF-8 lines. Read complete
// lines so multibyte text split across kernel reads is never appended in pieces.
func (p *peer) capture() error {
	reader := bufio.NewReaderSize(p.master, 256)
	for n := 0; ; n++ {
		line, err := reader.ReadSlice('\n')
		if err != nil {
			// Linux PTY masters report EIO when the last slave closes.
			if len(line) == 0 && (errors.Is(err, io.EOF) || errors.Is(err, unix.EIO)) {
				return nil
			}
			return fmt.Errorf("incomplete terminal line: %w", err)
		}
		if n >= 5 {
			return errors.New("unexpected terminal output")
		}
		if err := p.record.Append(string(line)); err != nil {
			return err
		}
	}
}

func (p *peer) sendSample() error {
	n, err := p.master.WriteString(sample)
	if err == nil && n != len(sample) {
		return io.ErrShortWrite
	}
	return err
}

// Unlike a read deadline, the lifetime context requests cooperative release.
// Report cancellation only if the peer acknowledged it with the fixed exit.
func (p *peer) finish(ctx context.Context) error {
	select {
	case <-ctx.Done():
		p.stop(ctx.Err())
		<-p.done
	case <-p.done:
	}
	if p.fail != nil {
		return p.fail
	}
	return p.cause
}
