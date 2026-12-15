package localprocess

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"golang.org/x/sys/windows"
)

func systemProgram(name string) (string, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// Match DC's Windows shell selection and cmd.exe verbatim quoting. Resolve
// bare programs on the host PATH, not in the caller-selected working folder.
func shellCommand(opt ShellOptions) (*exec.Cmd, string, error) {
	shell := opt.Shell
	if shell == "" {
		if path, err := systemProgram("WindowsPowerShell\\v1.0\\powershell.exe"); err == nil {
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				shell = path
			}
		}
		if shell == "" {
			var err error
			shell, err = systemProgram("cmd.exe")
			if err != nil {
				return nil, "", err
			}
		}
	}
	path, err := exec.LookPath(shell)
	if err != nil {
		return nil, shell, err
	}
	name := strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	var args []string
	attr := &syscall.SysProcAttr{HideWindow: true}
	switch name {
	case "cmd":
		args = []string{"/c", opt.Command}
		attr.CmdLine = windows.EscapeArg(path) + " /c " + opt.Command
	case "powershell":
		args = []string{"-Command", opt.Command}
	case "pwsh":
		args = []string{"-Login", "-Command", opt.Command}
	case "bash", "zsh", "fish":
		args = []string{"-l", "-c", opt.Command}
	default:
		args = []string{"-c", opt.Command}
	}
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = attr
	cmd.Dir = opt.Dir
	cmd.Env = append(append([]string{}, opt.Env...), "TERM=xterm-256color")
	return cmd, shell, cmd.Err
}

func launchShell(ctx context.Context, cmd *exec.Cmd, size *pty.Winsize) (processInput, *mergedOutput, error) {
	if size != nil {
		return nil, nil, errors.ErrUnsupported
	} // ConPTY is a separate transport, never silently replaced by pipes.
	input, childIn, err := processPipe(false)
	if err != nil {
		return nil, nil, err
	}
	defer childIn.Close()
	var keep bool
	defer func() {
		if !keep {
			input.Close()
		}
	}()
	out, childOut, err := processPipe(true)
	if err != nil {
		return nil, nil, err
	}
	defer childOut.Close()
	stderr, childErr, err := processPipe(true)
	if err != nil {
		out.Close()
		return nil, nil, err
	}
	defer childErr.Close()
	fail := func(err error) (processInput, *mergedOutput, error) {
		out.Close()
		stderr.Close()
		return nil, nil, err
	}
	// Fail before launch if the parent ends cannot honor cancellation.
	if err := input.SetWriteDeadline(time.Time{}); err != nil {
		return fail(err)
	}
	if err := out.SetReadDeadline(time.Time{}); err != nil {
		return fail(err)
	}
	if err := stderr.SetReadDeadline(time.Time{}); err != nil {
		return fail(err)
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	// libuv windowsHide with redirected stdio uses CREATE_NO_WINDOW.
	// A hidden window alone still shares the parent's console code page.
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	cmd.Stdin, cmd.Stdout, cmd.Stderr = childIn, childOut, childErr
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	childIn.Close()
	childOut.Close()
	childErr.Close()
	output := mergeWindowsOutput(out, stderr)
	keep = true
	return input, output, nil
}

func waitExit(cmd *exec.Cmd) localsession.Exit {
	err := cmd.Wait()
	if cmd.ProcessState == nil {
		return localsession.Exit{Err: err}
	}
	return localsession.Exit{Code: cmd.ProcessState.ExitCode()}
}
func acknowledgedStop(killed bool, exit localsession.Exit) bool { return killed && exit.Err == nil }

func startNative(ctx context.Context, cmd *exec.Cmd, size *pty.Winsize) (nativeLaunch, error) {
	if size == nil {
		return startStdio(ctx, cmd, nil)
	}
	return startConPTY(ctx, cmd, size)
}
