//go:build windows || darwin || linux

package localprocess

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

// ShellOptions are supplied by the authorized host, not an independent
// policy. The command is passed intact to the selected shell.
type ShellOptions struct {
	Shell, Command, Dir string
	Env                 []string
	// PTY is an explicit host choice; nil preserves the DC stdio path.
	PTY *pty.Winsize
}

// Process uses the existing Owner's retained output, cursor and lifecycle.
// PID is an observation, not a means to acquire another process.
type processInput interface {
	io.WriteCloser
	SetWriteDeadline(time.Time) error
}

// nativeLaunch holds the actual process and its one OS-specific waiter.
type nativeLaunch struct {
	input   processInput
	output  *mergedOutput
	process *os.Process
	wait    func() localsession.Exit
}

func startStdio(ctx context.Context, cmd *exec.Cmd, size *pty.Winsize) (nativeLaunch, error) {
	input, output, err := launchShell(ctx, cmd, size)
	if err != nil {
		return nativeLaunch{}, err
	}
	return nativeLaunch{input: input, output: output, process: cmd.Process, wait: func() localsession.Exit { return waitExit(cmd) }}, nil
}

type Process struct {
	sessionID int // assigned by Sessions before publication, independent of OS PID
	owner     *localsession.Owner
	handle    localsession.Handle
	cursor    *outputlog.Cursor
	output    *mergedOutput
	life      *lifetime
	input     processInput
	shell     string
	pid       int
	terminal  bool
	send      chan struct{}
}

func (p *Process) PID() int      { return p.pid }
func (p *Process) Shell() string { return p.shell }

// Start launches the shell with native stdio, as DC does for start_process.
// It never gives a caller an arbitrary-PID attach API.
func Start(ctx context.Context, owner *localsession.Owner, opt ShellOptions) (*Process, error) {
	var systemShell string
	if runtime.GOOS == "android" {
		systemShell = "/system/bin/sh"
	}
	return startWithSystemShell(ctx, owner, opt, systemShell)
}

// Android system programs must not resolve Termux's loader hooks or prefer
// its wrappers over /system/bin. Keep the original host environment intact.
func androidShellEnvironment(env []string, shell string) []string {
	out := make([]string, 0, len(env)+2)
	path := "/system/bin"
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		switch key {
		case "LD_PRELOAD", "LD_LIBRARY_PATH", "SHELL":
		case "PATH":
			if value != "" {
				path = "/system/bin:" + value
			}
		default:
			out = append(out, entry)
		}
	}
	return append(out, "SHELL="+shell, "PATH="+path)
}

func startWithSystemShell(ctx context.Context, owner *localsession.Owner, opt ShellOptions, systemShell string) (*Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd, shell, err := shellCommand(opt)
	if err != nil {
		return nil, err
	}
	h, err := owner.Reserve()
	if err != nil {
		return nil, err
	}
	var attached bool
	defer func() {
		if !attached {
			_, _ = owner.Stop(context.Background(), h, context.Canceled)
		}
	}()

	if systemShell != "" && shell == systemShell {
		cmd.Env = androidShellEnvironment(cmd.Env, systemShell)
	}
	native, err := startNative(ctx, cmd, opt.PTY)
	// Android may deny executing a default shell in Termux app storage.
	// Only retry a failed exec. Never replay a command after process start.
	var denied *os.PathError
	if systemShell != "" && opt.Shell == "" && shell != systemShell && cmd.Process == nil &&
		errors.As(err, &denied) && denied.Op == "fork/exec" && denied.Path == cmd.Path && errors.Is(denied.Err, os.ErrPermission) {
		first := err
		opt.Shell = systemShell
		cmd, shell, err = shellCommand(opt)
		if err == nil {
			cmd.Env = androidShellEnvironment(cmd.Env, systemShell)
			native, err = startNative(ctx, cmd, opt.PTY)
		}
		if err != nil {
			return nil, errors.Join(first, err)
		}
	}
	if err != nil {
		return nil, err
	}
	input, output := native.input, native.output
	life := &lifetime{process: native.process, input: input, terminate: terminateTree}
	if err := owner.Attach(h, output, life); err != nil {
		// The host still owns everything after a rejected handoff.
		// No consumer accepted the stream; release its blocked publication.
		outputErr := output.Close()
		_, stopErr := terminateTree(native.process)
		inputErr := input.Close()
		exit := native.wait()
		return nil, errors.Join(err, stopErr, exit.Err, outputErr, inputErr)
	}
	attached = true
	// One waiter reports real OS completion. A read timeout does not cancel
	// this command. Cancellation before returning the handle is cleaned up.
	go func() {
		exit := native.wait()
		life.mu.Lock()
		life.exited = true
		// Each OS decides whether the observed exit acknowledges a stop.
		exit.Stopped = acknowledgedStop(life.killed, exit)
		life.mu.Unlock()
		_ = owner.Reaped(h, exit)
	}()
	cursor, err := owner.Cursor(h)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_, stopErr := owner.Stop(context.Background(), h, context.Canceled)
		return nil, errors.Join(err, stopErr)
	}
	return &Process{owner: owner, handle: h, cursor: cursor, output: output, life: life, input: input, shell: shell, pid: native.process.Pid, terminal: opt.PTY != nil, send: make(chan struct{}, 1)}, nil
}

// lifetime is the existing Owner's release endpoint. Termination is scoped
// to the shell the host started and its observed descendants.
type lifetime struct {
	mu                         sync.Mutex
	process                    *os.Process
	input                      processInput
	exited, killed, terminated bool
	terminate                  func(*os.Process) (bool, error)
}

func (l *lifetime) terminateLocked() error {
	if l.exited || l.terminated {
		return nil
	}
	stopped, err := l.terminate(l.process)
	if err == nil {
		l.terminated = true
		l.killed = stopped
	}
	return err
}

// A failed force-termination must not close input or abandon output capture.
func (l *lifetime) Terminate() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.terminateLocked()
}

func (l *lifetime) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	err := l.terminateLocked()
	return errors.Join(err, l.input.Close())
}

func (p *Process) Read(offset int, length *int) (outputlog.Page, error) {
	return p.cursor.Read(offset, length)
}

func (p *Process) ReadNext(ctx context.Context, length *int) (outputlog.Page, error) {
	return p.cursor.ReadNext(ctx, length)
}

func (p *Process) Status() (localsession.Status, error) {
	return p.owner.Status(p.handle)
}

func (p *Process) Wait(ctx context.Context) (localsession.Result, error) {
	return p.owner.Wait(ctx, p.handle)
}

func (p *Process) Stop(ctx context.Context) (localsession.Result, error) {
	return p.owner.Stop(ctx, p.handle, context.Canceled)
}

// Send mirrors DC sendInput's newline convention. It is not a new shell
// command, and does not reset or consume the process output cursor.
func (p *Process) Send(ctx context.Context, input string) error {
	ctx, cancel := context.WithTimeout(ctx, outputlog.MaxWait)
	defer cancel()
	select {
	case p.send <- struct{}{}:
		defer func() { <-p.send }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !strings.HasSuffix(input, "\n") {
		input += "\n"
	}
	if p.terminal && runtime.GOOS == "windows" {
		// ConPTY receives console key input: Enter is CR, not a pipe LF.
		input = strings.ReplaceAll(strings.ReplaceAll(input, "\r\n", "\n"), "\n", "\r")
	}
	deadline, _ := ctx.Deadline()
	if err := p.input.SetWriteDeadline(deadline); err != nil {
		return err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = p.input.SetWriteDeadline(time.Now())
		close(done)
	})
	_, err := io.WriteString(p.input, input)
	if !stop() {
		<-done
	}
	// Send is the sole serialized input writer. The next Send installs
	// its own deadline, so resetting it after delivery is unnecessary and
	// can race the child's natural exit closing this endpoint.
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, os.ErrDeadlineExceeded) && !time.Now().Before(deadline) {
		// The kernel deadline can fire just before the context timer runs.
		return context.DeadlineExceeded
	}
	return err
}
