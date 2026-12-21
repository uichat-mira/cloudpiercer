//go:build darwin || linux

// Package localprocess connects a native shell to the existing localsession
// owner. Only a trusted host may create a session; MCP registration and the
// managed host grant are deliberately outside this package.
package localprocess

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/creack/pty"
	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"golang.org/x/sys/unix"
)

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
			} else if runtime.GOOS == "android" {
				shell = "/system/bin/sh"
				for _, env := range opt.Env {
					if prefix, ok := strings.CutPrefix(env, "PREFIX="); ok && filepath.IsAbs(prefix) {
						candidate := filepath.Join(prefix, "bin", "sh")
						if _, err := exec.LookPath(candidate); err == nil {
							shell = candidate
						}
					}
				}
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

// launchShell selects the native terminal transport before transferring the
// same endpoints to the existing Owner.
func launchShell(ctx context.Context, cmd *exec.Cmd, size *pty.Winsize) (processInput, *mergedOutput, error) {
	if size != nil {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		master, err := pty.StartWithSize(cmd, size)
		if err != nil {
			return nil, nil, err
		}
		fail := func(err error) (processInput, *mergedOutput, error) {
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

func waitExit(cmd *exec.Cmd) localsession.Exit {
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

	return exit
}
func acknowledgedStop(killed bool, exit localsession.Exit) bool { return killed && exit.Signal != "" }

func startNative(ctx context.Context, cmd *exec.Cmd, size *pty.Winsize) (nativeLaunch, error) {
	return startStdio(ctx, cmd, size)
}
