package localprocess

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"unsafe"

	"github.com/creack/pty"
	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"golang.org/x/sys/windows"
)

// ConPTY uses the same cancellable pipe endpoints and Owner as ordinary
// Windows stdio. The pseudo console remains open until the actual child
// exits (or is stopped); its output reader must drain during console close.
type conPTYInput struct {
	*hostPipe
	console windows.Handle
	once    sync.Once
	err     error
}

func (p *conPTYInput) Close() error {
	p.once.Do(func() {
		p.err = p.hostPipe.Close()
		windows.ClosePseudoConsole(p.console)
	})
	return p.err
}

// exec.Cmd.Environ supplies the stdlib's deduplicated, critical environment.
// Windows CreateProcess expects a sorted, double-NUL-terminated UTF-16 block.
func consoleEnvironment(env []string) ([]uint16, error) {
	sort.SliceStable(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	block := make([]uint16, 0)
	for _, v := range env {
		entry, err := windows.UTF16FromString(v)
		if err != nil {
			return nil, err
		}
		block = append(block, entry...)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	return append(block, 0), nil
}

func startConPTY(ctx context.Context, cmd *exec.Cmd, size *pty.Winsize) (nativeLaunch, error) {
	if size.Cols == 0 || size.Rows == 0 || size.Cols > 32767 || size.Rows > 32767 {
		return nativeLaunch{}, errors.New("invalid ConPTY size")
	}
	if err := ctx.Err(); err != nil {
		return nativeLaunch{}, err
	}
	exe, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		return nativeLaunch{}, err
	}
	line := cmd.SysProcAttr.CmdLine
	if line == "" {
		line = windows.ComposeCommandLine(cmd.Args)
	}
	arg, err := windows.UTF16PtrFromString(line)
	if err != nil {
		return nativeLaunch{}, err
	}
	env, err := consoleEnvironment(cmd.Environ())
	if err != nil {
		return nativeLaunch{}, err
	}
	var dir *uint16
	if cmd.Dir != "" {
		dir, err = windows.UTF16PtrFromString(cmd.Dir)
		if err != nil {
			return nativeLaunch{}, err
		}
	}
	input, childIn, err := processPipe(false)
	if err != nil {
		return nativeLaunch{}, err
	}
	defer childIn.Close()
	output, childOut, err := processPipe(true)
	if err != nil {
		input.Close()
		return nativeLaunch{}, err
	}
	defer childOut.Close()
	var transferred bool
	var pc windows.Handle
	defer func() {
		if !transferred {
			input.Close()
			output.Close()
			if pc != 0 {
				windows.ClosePseudoConsole(pc)
			}
		}
	}()
	if err := windows.CreatePseudoConsole(windows.Coord{X: int16(size.Cols), Y: int16(size.Rows)}, windows.Handle(childIn.Fd()), windows.Handle(childOut.Fd()), 0, &pc); err != nil {
		return nativeLaunch{}, fmt.Errorf("create ConPTY: %w", err)
	}
	childIn.Close()
	childOut.Close()
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nativeLaunch{}, err
	}
	defer attrs.Delete()
	// Pseudoconsole expects the HPCON value itself as lpValue.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&pc)), unsafe.Sizeof(pc)); err != nil {
		return nativeLaunch{}, err
	}
	if err := ctx.Err(); err != nil {
		return nativeLaunch{}, err
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.StartupInfo.Cb = uint32(unsafe.Sizeof(si))
	// Required on the tested Windows 10 host to avoid inheriting the
	// launcher's console handles instead of the attached pseudoconsole.
	si.StartupInfo.Flags = windows.STARTF_USESTDHANDLES
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(exe, arg, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT, &env[0], dir, &si.StartupInfo, &pi); err != nil {
		return nativeLaunch{}, fmt.Errorf("start ConPTY child: %w", err)
	}
	defer windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	// Acquire the Go process handle while the original creation handle
	// still holds the exact process identity, before handing it to Owner.
	process, err := os.FindProcess(int(pi.ProcessId))
	if err != nil {
		stopErr := windows.TerminateProcess(pi.Process, 1)
		return nativeLaunch{}, errors.Join(err, stopErr)
	}
	transferred = true
	return nativeLaunch{process: process, input: &conPTYInput{hostPipe: input, console: pc}, output: mergeWindowsStreams(output, nil, newTerminalScreen(int(size.Cols), int(size.Rows))), wait: func() localsession.Exit {
		state, err := process.Wait()
		if err != nil {
			return localsession.Exit{Err: err}
		}
		return localsession.Exit{Code: state.ExitCode()}
	}}, nil
}
