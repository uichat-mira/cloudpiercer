//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/creack/pty"
)

func launchPTY(t *testing.T, command string) *Process {
	t.Helper()
	dir := t.TempDir()
	p, err := Start(t.Context(), ownerForTest(t), ShellOptions{
		Shell: "/bin/sh", Command: command, Dir: dir, Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}, PTY: &pty.Winsize{Rows: 37, Cols: 91},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := p.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return p
}

func TestNativePTYInteraction(t *testing.T) {
	p := launchPTY(t, "test -t 0 && test -t 1 && test -t 2 || exit 97; stty size; printf 'ready>'; IFS= read -r line; printf 'reply:%s\\n' \"$line\"; exit 7")
	waitForText(t, p, "37 91", "ready>")
	if err := p.Send(t.Context(), "晨光 42"); err != nil {
		t.Fatal(err)
	}
	r, err := p.Wait(t.Context())
	if err != nil || !r.CodeKnown || r.Code != 7 {
		t.Fatal(r, err)
	}
	page, err := p.Read(-10, nil)
	text := strings.Join(page.Lines, "\n")
	if err != nil || !strings.Contains(text, "reply:晨光 42") || page.Exit == nil {
		t.Fatal(text, page.Exit, err)
	}
	t.Log("actual TTY on all three descriptors, size, echo, input, exit and retained output")
}

func TestNativePTYStop(t *testing.T) {
	p := launchPTY(t, "printf 'ready>'; IFS= read -r line")
	waitForText(t, p, "ready>")
	r, err := p.Stop(t.Context())
	if err != nil || !r.Reaped || !errors.Is(r.Cause, context.Canceled) {
		t.Fatal(r, err)
	}
}
