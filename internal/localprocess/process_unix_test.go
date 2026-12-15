//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
)

func ownerForTest(t *testing.T) *localsession.Owner {
	t.Helper()
	o := localsession.New()
	t.Cleanup(func() {
		if err := o.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return o
}

func launch(t *testing.T, o *localsession.Owner, command string) *Process {
	t.Helper()
	dir := t.TempDir()
	p, err := Start(t.Context(), o, ShellOptions{
		Shell: "/bin/sh", Command: command, Dir: dir,
		Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "LANG=C.UTF-8"},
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

func waitForText(t *testing.T, p *Process, want ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var text string
	for {
		page, err := p.ReadNext(ctx, nil)
		if err != nil {
			t.Fatalf("wait for %q: %q: %v", want, text, err)
		}
		text += strings.Join(page.Lines, "\n")
		if slices.ContainsFunc(want, func(w string) bool { return !strings.Contains(text, w) }) == false {
			return text
		}
		if page.Exit != nil {
			t.Fatalf("exited before %q: %q", want, text)
		}
	}
}

func TestNativeShellInteraction(t *testing.T) {
	p := launch(t, ownerForTest(t), "printf 'ready>'; IFS= read -r name; printf 'reply:%s\\n' \"$name\"; printf 'stderr marker\\n' >&2; exit 7")
	if p.PID() <= 0 || p.Shell() != "/bin/sh" {
		t.Fatal(p.PID(), p.Shell())
	}
	waitForText(t, p, "ready>")
	status, err := p.Status()
	if err != nil || status.Phase != localsession.Attached {
		t.Fatal(status, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if page, err := p.ReadNext(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(page, err)
	}
	if err := p.Send(t.Context(), "晨光 42"); err != nil {
		t.Fatal(err)
	}
	result, err := p.Wait(t.Context())
	if err != nil || !result.Reaped || !result.CodeKnown || result.Code != 7 || result.Cause != nil {
		t.Fatal(result, err)
	}
	page, err := p.Read(0, nil)
	text := strings.Join(page.Lines, "\n")
	if err != nil || page.Exit == nil || page.Exit.Code != 7 || !strings.Contains(text, "reply:晨光 42") || !strings.Contains(text, "stderr marker") {
		t.Fatal(page, err)
	}
	tail, err := p.Read(-2, nil)
	if err != nil || tail.Exit == nil || len(tail.Lines) != 2 {
		t.Fatal(tail, err)
	}
	empty, err := p.Read(0, nil)
	if err != nil || len(empty.Lines) != 0 || empty.Exit == nil {
		t.Fatal(empty, err)
	}
	t.Log("real shell input, observation timeout, both streams, exit=7 and retained cursor passed")
}

func TestSplitUTF8AcrossStreams(t *testing.T) {
	p := launch(t, ownerForTest(t), "printf 'stdout-start\\360\\237'; printf 'stderr-start\\360\\237' >&2; IFS= read -r x; printf '\\231\\202stdout-end\\n'; printf '\\232\\200stderr-end\\n' >&2")
	before := waitForText(t, p, "stdout-start", "stderr-start")
	if strings.Contains(before, "�") {
		t.Fatal(before)
	}
	if err := p.Send(t.Context(), "go"); err != nil {
		t.Fatal(err)
	}
	if r, err := p.Wait(t.Context()); err != nil || r.Code != 0 {
		t.Fatal(r, err)
	}
	page, err := p.Read(-10, nil)
	text := strings.Join(page.Lines, "\n")
	if err != nil || !strings.Contains(text, "🙂stdout-end") || !strings.Contains(text, "🚀stderr-end") || strings.Contains(text, "�") {
		t.Fatal(text, err)
	}
	t.Log("independent stream UTF-8 decoding passed")
}

func TestNativeExitAndStop(t *testing.T) {
	o := ownerForTest(t)
	a := launch(t, o, "printf 'ready>'; IFS= read -r x; printf '%s\\n' \"$x\"")
	b := launch(t, o, "printf 'other>'; IFS= read -r x; printf '%s\\n' \"$x\"")
	waitForText(t, a, "ready>")
	waitForText(t, b, "other>")
	stopped, err := a.Stop(t.Context())
	if err != nil || !stopped.Reaped || !errors.Is(stopped.Cause, context.Canceled) {
		t.Fatal(stopped, err)
	}
	if err := b.Send(t.Context(), "sibling alive"); err != nil {
		t.Fatal(err)
	}
	r, err := b.Wait(t.Context())
	if err != nil || r.Code != 0 || r.Cause != nil {
		t.Fatal(r, err)
	}
	page, err := b.Read(-1, nil)
	if err != nil || len(page.Lines) != 1 || !strings.Contains(page.Lines[0], "sibling alive") {
		t.Fatal(page, err)
	}
	t.Log("stopping a real child did not stop the sibling session")
}

func TestLateOutputAfterShellExit(t *testing.T) {
	p := launch(t, ownerForTest(t), "(sleep 0.1; printf 'late writer\\n') & exit 0")
	r, err := p.Wait(t.Context())
	if err != nil || r.Code != 0 {
		t.Fatal(r, err)
	}
	page, err := p.Read(0, nil)
	if err != nil || page.Exit == nil || !slices.Contains(page.Lines, "late writer") {
		t.Fatal(page, err)
	}
}

func TestLaunchFailureReturnsReservation(t *testing.T) {
	o := ownerForTest(t)
	for range 10 {
		p, err := Start(t.Context(), o, ShellOptions{Shell: filepath.Join(t.TempDir(), "missing-shell"), Command: "exit 0"})
		if p != nil || err == nil || errors.Is(err, localsession.ErrState) {
			t.Fatal(p, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if p, err := Start(ctx, o, ShellOptions{Shell: "/bin/sh", Command: "exit 0"}); p != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(p, err)
	}
	p := launch(t, o, "printf 'ok\\n'")
	if r, err := p.Wait(t.Context()); err != nil || r.Code != 0 {
		t.Fatal(r, err)
	}
}

func TestBlockedInputCancellation(t *testing.T) {
	p := launch(t, ownerForTest(t), "exec /bin/sleep 10")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := p.Send(ctx, strings.Repeat("x", 1<<20)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := p.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestNativeZshGrammar(t *testing.T) {
	shell, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed on this test host")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "marker.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	o := ownerForTest(t)
	p, err := Start(t.Context(), o, ShellOptions{
		Shell: shell, Command: "printf '%s\\n' *.txt(N)", Dir: dir,
		Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = p.Stop(context.Background()) })
	r, err := p.Wait(t.Context())
	if err != nil || r.Code != 0 {
		t.Fatal(r, err)
	}
	page, err := p.Read(-10, nil)
	if err != nil || !slices.Contains(page.Lines, "marker.txt") {
		t.Fatal(fmt.Sprint(page), err)
	}
}
