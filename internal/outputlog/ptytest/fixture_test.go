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
	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
	"golang.org/x/sys/unix"
)

type peer struct {
	owner    *localsession.Owner
	handle   localsession.Handle
	master   *os.File
	reported chan struct{}
}

// Admission precedes PTY allocation and launch. No caller-selected executable,
// argument, environment, working directory or process identifier.
func startPeer(t *testing.T, owner *localsession.Owner) (*peer, error) {
	t.Helper()
	h, err := owner.Reserve()
	if err != nil {
		return nil, err
	}
	attached := false
	defer func() {
		if !attached {
			_, _ = owner.Stop(context.Background(), h, context.Canceled)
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
	stream := &terminalOutput{reader: bufio.NewReaderSize(master, 256), master: master}
	if err := owner.Attach(h, stream, lifetime); err != nil {
		defer disarm()
		return nil, errors.Join(err, lifetime.Close(), cmd.Wait(), master.Close())
	}
	attached = true
	p := &peer{owner: owner, handle: h, master: master, reported: make(chan struct{})}
	go func() {
		defer close(p.reported)
		defer disarm()
		waitErr := cmd.Wait()
		var exit localsession.Exit
		if cmd.ProcessState == nil || !cmd.ProcessState.Exited() {
			exit.Err = errors.Join(waitErr, errors.New("missing normal fixture exit"))
		} else {
			exit.Code = cmd.ProcessState.ExitCode()
			exit.Stopped = exit.Code == canceledExit
			if !exit.Stopped && waitErr != nil {
				exit.Err = fmt.Errorf("peer exit %d: %w", exit.Code, waitErr)
			}
		}
		if err := owner.Reaped(h, exit); err != nil {
			t.Errorf("reporting peer exit: %v", err)
		}
	}()
	t.Cleanup(func() {
		if _, err := owner.Stop(context.Background(), h, context.Canceled); err != nil {
			t.Errorf("fixture cleanup: %v", err)
			disarm()
		}
		select {
		case <-p.reported:
		case <-time.After(localsession.ShutdownLimit):
			t.Error("fixture waiter did not return")
		}
	})
	return p, nil
}

// Keep the fixed five-line protocol and PTY-specific EOF handling in tests.
// The session component only receives the read/close side of this stream.
type terminalOutput struct {
	reader *bufio.Reader
	master *os.File
	lines  int
}

func (s *terminalOutput) Read(dst []byte) (int, error) {
	line, err := s.reader.ReadSlice('\n')
	if err != nil {
		if len(line) == 0 && (errors.Is(err, io.EOF) || errors.Is(err, unix.EIO)) {
			return 0, io.EOF
		}
		return 0, fmt.Errorf("incomplete terminal line: %w", err)
	}
	s.lines++
	if s.lines > 5 || len(line) > len(dst) {
		return 0, errors.New("unexpected terminal output")
	}
	return copy(dst, line), nil
}

func (s *terminalOutput) Close() error { return s.master.Close() }

func (p *peer) cursor(t *testing.T) *outputlog.Cursor {
	t.Helper()
	c, err := p.owner.Cursor(p.handle)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (p *peer) sendSample() error {
	n, err := p.master.WriteString(sample)
	if err == nil && n != len(sample) {
		return io.ErrShortWrite
	}
	return err
}

func (p *peer) finish(ctx context.Context) error {
	result, err := p.owner.Wait(ctx, p.handle)
	if ctx.Err() != nil && err == ctx.Err() && !result.Reaped {
		result, err = p.owner.Stop(context.Background(), p.handle, ctx.Err())
	}
	if err != nil {
		return err
	}
	return result.Cause
}
