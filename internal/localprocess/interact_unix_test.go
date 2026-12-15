//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
)

func waitPrompt(t *testing.T, p *Process, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s, err := p.Status()
		if err != nil {
			t.Fatal(err)
		}
		if s.Phase == localsession.Attached && s.Prompt == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s, err := p.Status()
	t.Fatalf("prompt %q not observed: %+v %v", want, s, err)
}

func interact(t *testing.T, p *Process, input string) Interaction {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r, err := p.Interact(ctx, input, true)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestNativeInteractionSnapshot(t *testing.T) {
	p := launch(t, ownerForTest(t), "printf '>>> '; while IFS= read -r line; do printf '%s\\n>>> ' \"$line\"; done")
	// Wait until the initial text has actually entered the record.
	waitForText(t, p, ">>> ")
	waitPrompt(t, p, ">>> ")
	for _, input := range []string{"10", "晨光 42", "+ a", "> b"} {
		r := interact(t, p, input)
		if r.TimedOut || r.Status.Prompt != ">>> " || r.Output != input {
			t.Fatalf("input %q: %+v", input, r)
		}
	}
	page, err := p.Read(0, nil)
	if err != nil || !strings.Contains(strings.Join(page.Lines, "\n"), "10") {
		t.Fatal("interaction consumed raw cursor", page, err)
	}
}

func TestNativeInteractionOldPromptDoesNotEndWait(t *testing.T) {
	p := launch(t, ownerForTest(t), "printf '>>> '; IFS= read -r line; printf 'working\\n'; IFS= read -r line")
	waitForText(t, p, ">>> ")
	waitPrompt(t, p, ">>> ")
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	r, err := p.Interact(ctx, "go", true)
	if err != nil || !r.TimedOut || r.Status.Prompt != "" || r.Output != "working" {
		t.Fatal(r, err)
	}
}

func TestNativeTerminalControlBytes(t *testing.T) {
	p := launch(t, ownerForTest(t), "printf '\\033[31mred\\033[0m\\000\\b\\n'; printf 'ready>'; IFS= read -r line; printf '%s\\n' \"$line\"")
	waitForText(t, p, "ready>")
	page, err := p.Read(-10, nil)
	if err != nil || !strings.Contains(strings.Join(page.Lines, "\n"), "\x1b[31mred\x1b[0m\x00\b") {
		t.Fatal(page, err)
	}
	if err := p.Send(t.Context(), "alive"); err != nil {
		t.Fatal(err)
	}
	if r, err := p.Wait(t.Context()); err != nil || !r.CodeKnown || r.Code != 0 {
		t.Fatal(r, err)
	}
}

func TestPollBothReadyAndLaterOutput(t *testing.T) {
	// Queue both pipes before starting the poll, exactly the condition
	// the upstream busy-event-loop test creates.
	out, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outW.Close()
	stderr, errW, err := os.Pipe()
	if err != nil {
		out.Close()
		t.Fatal(err)
	}
	defer errW.Close()
	if _, err := errW.WriteString(">>> "); err != nil {
		t.Fatal(err)
	}
	if _, err := outW.WriteString("hello\n"); err != nil {
		t.Fatal(err)
	}
	m, err := mergeOutput(out, stderr)
	if err != nil {
		out.Close()
		stderr.Close()
		t.Fatal(err)
	}
	defer m.Close()
	buf := make([]byte, 64)
	n, err := m.Read(buf)
	if err != nil || string(buf[:n]) != "hello\n" {
		t.Fatal(string(buf[:n]), err)
	}
	m.Published(n)
	if got := m.PublishedPrompt(); got != "" {
		t.Fatal("prompt visible before entire batch is retained", got)
	}
	n, err = m.Read(buf)
	if err != nil || string(buf[:n]) != ">>> " {
		t.Fatal(string(buf[:n]), err)
	}
	if got := m.PublishedPrompt(); got != "" {
		t.Fatal("pipe read alone exposed prompt", got)
	}
	m.Published(n)
	if got := m.PublishedPrompt(); got != ">>> " {
		t.Fatal("lost same-poll prompt", got)
	}
	if _, err := outW.WriteString("later\n"); err != nil {
		t.Fatal(err)
	}
	n, err = m.Read(buf)
	if err != nil || string(buf[:n]) != "later\n" || m.Prompt() != "" {
		t.Fatal(string(buf[:n]), m.Prompt(), err)
	}
}

func TestDCStderrPromptFixture(t *testing.T) {
	if os.Getenv("CP_DC_ORACLE") != "1" {
		t.Skip("pinned DC fixture is opt-in")
	}
	checkout, node := os.Getenv("CP_DC_CHECKOUT"), os.Getenv("CP_DC_NODE")
	if checkout == "" || node == "" {
		t.Fatal("set oracle paths")
	}
	for _, mode := range []string{"python", "shell", "node"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			p, err := Start(t.Context(), ownerForTest(t), ShellOptions{
				Shell: "/bin/sh", Dir: dir, Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin"},
				Command: "exec " + quoteShell(node) + " " + quoteShell(filepath.Join(checkout, "test", "fixtures", "stderr-prompt-repl.js")) + " " + mode,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := p.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			})
			prompt := map[string]string{"python": ">>> ", "shell": "$ ", "node": "> "}[mode]
			waitForText(t, p, prompt)
			waitPrompt(t, p, prompt)
			for _, input := range []string{"prompt-first hello", "output-first hello"} {
				r := interact(t, p, input)
				if r.TimedOut || r.Status.Prompt != prompt || !strings.Contains(r.Output, "hello") {
					t.Fatalf("%s: %+v", input, r)
				}
			}
			if _, err := p.Interact(t.Context(), "later-output still running", false); err != nil {
				t.Fatal(err)
			}
			// Explicit pages do not consume the ordinary read cursor.
			deadline := time.Now().Add(5 * time.Second)
			found := false
			for time.Now().Before(deadline) {
				page, err := p.Read(-10, nil)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(strings.Join(page.Lines, "\n"), "still running") {
					found = true
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if !found {
				t.Fatal("later fixture output missing")
			}
			waitPrompt(t, p, "")
		})
	}
}

func TestInteractionCanceled(t *testing.T) {
	p := launch(t, ownerForTest(t), "printf 'ready>'; IFS= read -r line")
	waitForText(t, p, "ready>")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.Interact(ctx, "go", true); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := p.Send(t.Context(), "go"); err != nil {
		t.Fatal(err)
	}
}
