//go:build !windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestTermuxWorkspace(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	want := filepath.Join(home, "workspace")
	dirs, cwd, err := nativeDirectories("", "android")
	if err != nil || len(dirs) != 1 || dirs[0] != want || cwd != want {
		t.Fatalf("default grant %v cwd %q: %v", dirs, cwd, err)
	}
	if _, err := os.Lstat(want); !os.IsNotExist(err) {
		t.Fatal("created workspace before consent")
	}
	for range 2 {
		if err := ensureTermuxWorkspace(want); err != nil {
			t.Fatal(err)
		}
	}
	if info, err := os.Lstat(want); err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		t.Fatalf("workspace %v: %v", info, err)
	}
	if err := os.Remove(want); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, want); err != nil {
		t.Fatal(err)
	}
	if err := ensureTermuxWorkspace(want); err == nil {
		t.Fatal("followed workspace symlink")
	}
	dirs, cwd, err = nativeDirectories(home, "android")
	if err != nil || len(dirs) != 1 || dirs[0] != home || cwd != home {
		t.Fatalf("explicit grant %v cwd %q: %v", dirs, cwd, err)
	}
}

func TestTermuxCLIInExistingShell(t *testing.T) {
	home := t.TempDir()
	prefix := filepath.Join(home, "usr")
	bin := filepath.Join(prefix, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "Cloudpiercer")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	exe := cliExecutable(root)
	if err := os.WriteFile(exe, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PREFIX", prefix)
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("PATH", bin)
	for range 2 {
		if err := linkTermuxCLI(root); err != nil {
			t.Fatal(err)
		}
		got, err := exec.LookPath("cloudpiercer")
		if err != nil {
			t.Fatal(err)
		}
		if target, err := os.Readlink(got); err != nil || target != exe {
			t.Fatalf("target %q: %v", target, err)
		}
	}
	for _, name := range []string{".bashrc", ".profile"} {
		if _, err := os.Stat(filepath.Join(home, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected profile %s", name)
		}
	}
	link := filepath.Join(bin, "cloudpiercer")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(link, []byte("existing"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := linkTermuxCLI(root); err == nil {
		t.Fatal("accepted conflicting command")
	}
	if data, err := os.ReadFile(link); err != nil || string(data) != "existing" {
		t.Fatal("replaced existing command")
	}
}

func TestTermuxSupervisorPermissionAndReadiness(t *testing.T) {
	dir := t.TempDir()
	sv := filepath.Join(dir, "sv")
	script := []byte("#!/bin/sh\n[ \"$1\" = status ] || exit 5\n[ -e \"$2/ready\" ] && exit 0\n: > \"$2/ready\"\nexit 1\n")
	if err := os.WriteFile(sv, script, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := waitTermuxSupervisor(ctx, sv, dir); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("lost spawn error: %v", err)
	}
	if err := os.Chmod(sv, 0700); err != nil {
		t.Fatal(err)
	}
	if err := waitTermuxSupervisor(ctx, sv, dir); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := waitTermuxSupervisor(ctx, sv, dir); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
