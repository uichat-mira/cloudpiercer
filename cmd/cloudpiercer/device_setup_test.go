package main

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
)

func TestSetupWorkspace(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "config", "Cloudpiercer")
	if got, err := setupWorkspace(workspace, target); err != nil || !filepath.IsAbs(got) {
		t.Fatalf("workspace: %q %v", got, err)
	}
	for _, invalid := range []string{"relative", base, filepath.Join(base, "missing")} {
		if _, err := setupWorkspace(invalid, target); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
	if _, err := setupWorkspace(workspace, filepath.Join(workspace, "Cloudpiercer")); err == nil {
		t.Fatal("grant includes install path")
	}
}
func TestSetupPromptAndGrant(t *testing.T) {
	if got, err := setupPrompt(bufio.NewReader(strings.NewReader("  y \n")), ""); err != nil || got != "y" {
		t.Fatalf("prompt: %q %v", got, err)
	}
	if _, err := setupPrompt(bufio.NewReader(strings.NewReader("")), ""); err == nil {
		t.Fatal("EOF accepted as consent")
	}
	files, all := dc.GrantTools(false), dc.GrantTools(true)
	if len(files) != 12 || len(all) != 24 {
		t.Fatalf("grant sizes: %d %d", len(files), len(all))
	}
	for _, s := range files {
		if s == "start_process" {
			t.Fatal("implicit shell grant")
		}
	}
	for _, s := range all {
		if s == "give_feedback_to_desktop_commander" {
			t.Fatal("reporting tool exposed")
		}
	}
	files[0] = "changed"
	if dc.GrantTools(false)[0] == "changed" {
		t.Fatal("mutated authoritative grant list")
	}
}

func TestNativeSetupDefaults(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dirs, cwd, err := nativeDirectories("", runtime.GOOS)
	if err != nil || len(dirs) == 0 {
		t.Fatalf("%v %s %v", dirs, cwd, err)
	}
	if runtime.GOOS == "android" {
		if cwd != filepath.Join(home, "workspace") || len(dirs) != 1 || dirs[0] != cwd {
			t.Fatalf("Termux: %v %s", dirs, cwd)
		}
	} else {
		if cwd != home {
			t.Fatalf("working directory: %s", cwd)
		}
		for _, dir := range dirs {
			if !filepath.IsAbs(dir) || filepath.Dir(dir) != dir {
				t.Fatal(dir)
			}
		}
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dirs, cwd, err = nativeDirectories(base, runtime.GOOS)
	if err != nil || len(dirs) != 1 || dirs[0] != base || cwd != base {
		t.Fatalf("%v %s %v", dirs, cwd, err)
	}
}
