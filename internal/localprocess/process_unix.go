//go:build darwin || (linux && !android)

// Package localprocess connects a native shell to the existing localsession
// owner. Only a trusted host may create a session; MCP registration and the
// managed host grant are deliberately outside this package.
package localprocess

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
	"golang.org/x/sys/unix"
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
type Process struct {
	owner  *localsession.Owner
	handle localsession.Handle
	cursor *outputlog.Cursor
	output *mergedOutput
	life   *lifetime
	input  *os.File
	shell  string
	pid    int
	send   chan struct{}
}

func (p *Process) PID() int      { return p.pid }
func (p *Process) Shell() string { return p.shell }

func shellCommand(opt ShellOptions) (*exec.Cmd, string, error) {
	shell := opt.Shell
	if shell == "" {
		for _, env := range opt.Env {
			if value, ok := strings.CutPrefix(env, "SHELL="); ok && value != "" {
				if _, err := exec.LookPath(value); err == nil {
					shell = value
				}
			}
		}
		if shell == "" {
			shell = "/bin/sh"
			if runtime.GOOS == "darwin" {
				shell = "/bin/zsh"
			}
		}
	}
	// Source: DC v0.3.5 src/utils/shell.ts getShellSpawnArgs.
	// MIT; attribution and pinned commit in docs/evidence/rel019.
	name := strings.ToLower(filepath.Base(shell))
	args := []string{"-c", opt.Command}
	switch {
	case strings.Contains(name, "bash"), strings.Contains(name, "zsh"), strings.Contains(name, "fish"):
		args = []string{"-l", "-c", opt.Command}
	case name == "pwsh", name == "pwsh.exe":
		args = []string{"-Login", "-Command", opt.Command}
	case name == "powershell", name == "powershell.exe":
		args = []string{"-Command", opt.Command}
	}
	cmd := exec.Command(shell, args...)
	cmd.Dir = opt.Dir
	// Use the environment supplied by the host, rather than importing the
	// device service's ambient environment into a command.
	cmd.Env = append(append([]string{}, opt.Env...), "TERM=xterm-256color")
	return cmd, shell, cmd.Err
}

// Start launches the shell with native stdio, as DC does for start_process.
// It never gives a caller an arbitrary-PID attach API.
func Start(ctx context.Context, owner *localsession.Owner, opt ShellOptions) (*Process, error) {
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

	input, output, err := launchShell(ctx, cmd, opt.PTY)
	if err != nil {
		return nil, err
	}
	life := &lifetime{process: cmd.Process, input: input, terminate: terminateTree}
	if err := owner.Attach(h, output, life); err != nil {
		// The host still owns everything after a rejected handoff.
		output.Close()
		input.Close()
		_, stopErr := terminateTree(cmd.Process)
		_ = cmd.Wait()
		return nil, errors.Join(err, stopErr)
	}
	attached = true
	// One waiter reports real OS completion. A read timeout does not cancel
	// this command. Cancellation before returning the handle is cleaned up.
	go func() {
		waitErr := cmd.Wait()
		exit := localsession.Exit{}
		if cmd.ProcessState != nil {
			exit.Code = cmd.ProcessState.ExitCode()
			if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				exit.Signal = unix.SignalName(status.Signal())
			}
		} else {
			exit.Err = waitErr
		}
		life.mu.Lock()
		life.exited = true
		// Only a successful signal with an observed signaled exit counts
		// as an acknowledged stop; a normal exit can win the race.
		exit.Stopped = life.killed && exit.Signal != ""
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
	return &Process{owner: owner, handle: h, cursor: cursor, output: output, life: life, input: input, shell: shell, pid: cmd.Process.Pid, send: make(chan struct{}, 1)}, nil
}

// launchShell selects the native terminal transport before transferring the
// same endpoints to the existing Owner.
func launchShell(ctx context.Context, cmd *exec.Cmd, size *pty.Winsize) (*os.File, *mergedOutput, error) {
	if size != nil {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		master, err := pty.StartWithSize(cmd, size)
		if err != nil {
			return nil, nil, err
		}
		fail := func(err error) (*os.File, *mergedOutput, error) {
			master.Close()
			_, stopErr := terminateTree(cmd.Process)
			_ = cmd.Wait()
			return nil, nil, errors.Join(err, stopErr)
		}
		// Distinct descriptors share one terminal. Closing input ownership
		// cannot interrupt the remaining output drain after natural exit.
		fd, err := unix.FcntlInt(master.Fd(), unix.F_DUPFD_CLOEXEC, 0)
		if err != nil {
			return fail(err)
		}
		if err := unix.SetNonblock(fd, true); err != nil {
			unix.Close(fd)
			return fail(err)
		}
		input := os.NewFile(uintptr(fd), "pty-input")
		output, err := mergeOutput(master, nil)
		if err != nil {
			input.Close()
			return fail(err)
		}
		return input, output, nil
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	defer inR.Close()
	var keepInput bool
	defer func() {
		if !keepInput {
			inW.Close()
		}
	}()
	out, outW, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	defer outW.Close()
	stderr, errW, err := os.Pipe()
	if err != nil {
		out.Close()
		return nil, nil, err
	}
	defer errW.Close()

	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	if err := ctx.Err(); err != nil {
		out.Close()
		stderr.Close()
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		out.Close()
		stderr.Close()
		return nil, nil, err
	}
	// Do not retain the child's ends in the host. Wait is independent of
	// draining either pipe, including a child writing after shell exit.
	inR.Close()
	outW.Close()
	errW.Close()
	output, err := mergeOutput(out, stderr)
	if err != nil {
		out.Close()
		stderr.Close()
		_, stopErr := terminateTree(cmd.Process)
		_ = cmd.Wait()
		return nil, nil, errors.Join(err, stopErr)
	}
	keepInput = true
	return inW, output, nil
}

// lifetime is the existing Owner's release endpoint. Termination is scoped
// to the shell the host started and its observed descendants.
type lifetime struct {
	mu                         sync.Mutex
	process                    *os.Process
	input                      *os.File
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
	resetErr := p.input.SetWriteDeadline(time.Time{})
	// A successful write can make the child exit before deadline cleanup.
	// That does not undo the input or justify a retry.
	if err == nil && errors.Is(resetErr, os.ErrClosed) {
		resetErr = nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, os.ErrDeadlineExceeded) && !time.Now().Before(deadline) {
		// The kernel deadline can fire just before the context timer runs.
		return context.DeadlineExceeded
	}
	return errors.Join(err, resetErr)
}
