package localprocess

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// DC uses the native taskkill /T /F path on Windows. Retain the actual
// started process handle while the command runs and verify root termination.
func terminateTree(process *os.Process) (bool, error) {
	var killed bool
	var runErr error
	err := process.WithHandle(func(handle uintptr) {
		killed, runErr = terminateOwnedTree(windows.Handle(handle), process.Pid)
	})
	if errors.Is(err, os.ErrProcessDone) {
		return false, nil
	}
	return killed, errors.Join(err, runErr)
}

func terminateOwnedTree(h windows.Handle, pid int) (bool, error) {
	state, err := windows.WaitForSingleObject(h, 0)
	if err != nil {
		return false, err
	}
	if state == windows.WAIT_OBJECT_0 {
		return false, nil
	}
	path, err := systemProgram("taskkill.exe")
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "/PID", strconv.Itoa(pid), "/T", "/F")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("taskkill: %w: %s", err, out)
	}
	state, err = windows.WaitForSingleObject(h, 2000)
	if err != nil {
		return false, err
	}
	if state != windows.WAIT_OBJECT_0 {
		return false, errors.New("process remained live after taskkill")
	}
	return true, nil
}
