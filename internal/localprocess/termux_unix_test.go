//go:build darwin || (linux && !android)

package localprocess

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// An executable script with an unexecutable interpreter passes LookPath but
// the kernel denies fork/exec. Exercise the real launcher and its ownership.
func TestTermuxShellPermission(t *testing.T) {
	dir := t.TempDir()
	interp := filepath.Join(dir, "not-executable")
	if err := os.WriteFile(interp, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	shell := filepath.Join(dir, "shell")
	if err := os.WriteFile(shell, []byte("#!"+interp+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	opts := ShellOptions{Dir: dir, Env: []string{"SHELL=" + shell, "PATH=/usr/bin:/bin", "MARK=ok"}, Command: "printf '%s\\n' \"$MARK\""}
	o := ownerForTest(t)
	if _, err := Start(t.Context(), o, opts); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected permission error outside Android, got %v", err)
	}
	p, err := startWithSystemShell(t.Context(), o, opts, "/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	if p.Shell() != "/bin/sh" {
		t.Fatal(p.Shell())
	}
	if r, err := p.Wait(t.Context()); err != nil || r.Code != 0 {
		t.Fatal(r, err)
	}
	page, err := p.Read(0, nil)
	if err != nil || !slices.Contains(page.Lines, "ok") {
		t.Fatal(page, err)
	}
	opts.Shell = shell
	if _, err = startWithSystemShell(t.Context(), o, opts, "/bin/sh"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("explicit shell replaced: %v", err)
	}
	opts.Shell = ""
	if err := os.WriteFile(shell, []byte("#!/missing/termux-interpreter\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = startWithSystemShell(t.Context(), o, opts, "/bin/sh"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected retry: %v", err)
	}
	opts.Env = []string{"SHELL=/bin/sh", "PATH=/bin"}
	opts.Command = "exit 126"
	p, err = startWithSystemShell(t.Context(), o, opts, "/unusable/fallback")
	if err != nil {
		t.Fatal(err)
	}
	if r, err := p.Wait(t.Context()); err != nil || r.Code != 126 || p.Shell() != "/bin/sh" {
		t.Fatal(r, err, p.Shell())
	}
}

func TestAndroidSystemShellEnvironment(t *testing.T) {
	env := []string{"LD_PRELOAD=/app/private.so", "LD_LIBRARY_PATH=/app/lib", "PATH=/app/bin", "HOME=/home/app", "SHELL=/app/bin/bash", "PREFIX=/app"}
	got := androidShellEnvironment(env, "/system/bin/sh")
	for _, want := range []string{"SHELL=/system/bin/sh", "PATH=/system/bin:/app/bin", "HOME=/home/app", "PREFIX=/app"} {
		if !slices.Contains(got, want) {
			t.Fatal(got)
		}
	}
	for _, entry := range got {
		if strings.HasPrefix(entry, "LD_") || entry == "SHELL=/app/bin/bash" {
			t.Fatal(got)
		}
	}
	if env[0] != "LD_PRELOAD=/app/private.so" {
		t.Fatal("changed caller environment")
	}
}
