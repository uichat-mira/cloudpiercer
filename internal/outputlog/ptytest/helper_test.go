//go:build rel019fixture && (linux || darwin)

// Package ptytest is an opt-in fixture. Only the compiled test binary runs,
// once as a fixed PTY peer and once more as its one fixed child.
package ptytest

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

const (
	role         = "CLOUDPIERCER_REL019_FIXTURE"
	rows, cols   = 29, 91
	sample       = "晨光 42\n"
	readyLine    = "terminal ready"
	reapedLine   = "child reaped"
	canceledExit = 23
)

// Helpers receive no arguments, inherited environment, command or path.
// Ordinary test invocation (including -test.run) always goes through m.Run.
func TestMain(m *testing.M) {
	if len(os.Args) == 1 {
		switch os.Getenv(role) {
		case "peer":
			os.Exit(runPeer())
		case "leaf":
			os.Exit(runLeaf())
		}
	}
	os.Exit(m.Run())
}

// The child has no terminal. It acknowledges startup and waits only for EOF
// from its immediate parent. Even an unexpected parent exit closes that pipe.
func runLeaf() int {
	if !privatePipe(0) || !privatePipe(1) {
		return 30
	}
	if _, err := os.Stdout.WriteString("R"); err != nil {
		return 31
	}
	var b [1]byte
	if n, err := os.Stdin.Read(b[:]); n != 0 || err != io.EOF {
		return 32
	}
	return 0
}

func privatePipe(fd int) bool {
	var stat unix.Stat_t
	return unix.Fstat(fd, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFIFO
}

func prepareTerminal() bool {
	for _, stream := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
		y, x, err := pty.Getsize(stream)
		if err != nil || y != rows || x != cols {
			return false
		}
		if _, err := unix.IoctlGetTermios(int(stream.Fd()), getTermios); err != nil {
			return false
		}
	}
	// The reply must come from this code, not the terminal's echo mode.
	attr, err := unix.IoctlGetTermios(0, getTermios)
	if err != nil {
		return false
	}
	attr.Lflag |= unix.ICANON
	attr.Lflag &^= unix.ECHO | unix.ECHONL
	attr.Oflag &^= unix.OPOST
	return unix.IoctlSetTermios(0, setTermios, attr) == nil
}

func runPeer() int {
	// Descriptor 3 is the private lifetime pipe passed through ExtraFiles.
	const control = 3
	if !privatePipe(control) {
		return 40
	}
	unix.CloseOnExec(control)
	if !prepareTerminal() {
		return 41
	}
	exe, err := os.Executable()
	if err != nil {
		return 42
	}
	// Backstop only. All normal and canceled paths close the child's stdin
	// and wait for a successful natural exit before reporting reclamation.
	safety, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	child := exec.CommandContext(safety, exe)
	child.Env = []string{role + "=leaf"}
	lifetime, err := child.StdinPipe()
	if err != nil {
		return 43
	}
	ack, err := child.StdoutPipe()
	if err != nil {
		lifetime.Close()
		return 44
	}
	if err := child.Start(); err != nil {
		return 45
	}
	code := 46
	var marker [1]byte
	if _, err := io.ReadFull(ack, marker[:]); err == nil && marker[0] == 'R' {
		code = exchange()
	}
	closeErr := lifetime.Close()
	waitErr := child.Wait()
	if closeErr != nil || waitErr != nil || !child.ProcessState.Success() {
		return 47
	}
	if _, err := os.Stdout.WriteString(reapedLine + "\n"); err != nil {
		return 48
	}
	return code
}

func exchange() int {
	if _, err := os.Stdout.WriteString(readyLine + "\n"); err != nil {
		return 51
	}
	// A lifetime EOF requests cooperative cancellation. Only the PTY can
	// carry the single fixed, non-command text exchange.
	fds := []unix.PollFd{{Fd: 0, Events: unix.POLLIN}, {Fd: 3, Events: unix.POLLIN}}
	deadline := time.Now().Add(8 * time.Second)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return 52
		}
		_, err := unix.Poll(fds, int(left.Milliseconds())+1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 53
		}
		if fds[1].Revents&unix.POLLHUP != 0 {
			return canceledExit
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			return 54
		}
		var buf [64]byte
		n, err := os.Stdin.Read(buf[:])
		if err != nil || string(buf[:n]) != sample {
			return 55
		}
		if _, err := os.Stdout.WriteString("echo " + string(buf[:n]) + "line one\nline two\n"); err != nil {
			return 56
		}
		return 0
	}
}
