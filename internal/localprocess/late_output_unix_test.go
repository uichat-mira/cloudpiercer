//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
)

func TestDCLateOutputAfterExit(t *testing.T) {
	if os.Getenv("CP_DC_ORACLE") != "1" {
		t.Skip("pinned DC fixture is opt-in")
	}
	node, checkout := os.Getenv("CP_DC_NODE"), os.Getenv("CP_DC_CHECKOUT")
	if node == "" || checkout == "" {
		t.Fatal("set pinned oracle paths")
	}
	dir := t.TempDir()
	trigger := filepath.Join(dir, "go")
	s := NewSessions()
	t.Cleanup(func() {
		_ = os.WriteFile(trigger, nil, 0600)
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	started, err := s.Launch(t.Context(), ShellOptions{Shell: "/bin/sh", Dir: dir, Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}, Command: "exec " + quoteShell(node) + " " + quoteShell(filepath.Join(checkout, "test", "fixtures", "process-exit.js")) + " late-writer " + quoteShell(trigger)}, 5*time.Second)
	if err != nil || !(started.Status.Phase == localsession.Draining || started.Status.Phase == localsession.Finished) {
		t.Fatal(started, err)
	}
	p, err := s.Get(started.PID)
	if err != nil {
		t.Fatal(err)
	}
	page, err := p.Read(0, nil)
	if err != nil || page.Exit == nil || page.Exit.Code != 0 {
		t.Fatal(page, err)
	}
	list, err := s.List()
	if err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	// Exceed the old local 2s grace, then trigger the unchanged fixture.
	time.Sleep(localsession.DrainGrace + 200*time.Millisecond)
	if err := os.WriteFile(trigger, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if r, err := p.Wait(t.Context()); err != nil || !r.Reaped || r.Code != 0 {
		t.Fatal(r, err)
	}
	page, err = p.Read(0, nil)
	if err != nil || page.Exit == nil || !strings.Contains(strings.Join(page.Lines, "\n"), "written after the exit") {
		t.Fatal(page, err)
	}
	t.Log("OS exit reported before trigger, original fixture late output retained beyond former drain grace")
}
