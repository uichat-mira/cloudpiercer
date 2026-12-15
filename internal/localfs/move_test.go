//go:build linux || darwin || windows

package localfs

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestMoveDirectoryEntry(t *testing.T) {
	base := t.TempDir()
	aPath, bPath := filepath.Join(base, "a"), filepath.Join(base, "b")
	for _, p := range []string{aPath, bPath} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	a, err := os.OpenRoot(aPath)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := os.OpenRoot(bPath)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	r, err := New([]*os.Root{a, b}, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Mkdir("tree", 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.WriteFile("tree/file", []byte("bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := r.Move(t.Context(), filepath.Join(aPath, "tree"), filepath.Join(bPath, "renamed")); err != nil {
		t.Fatal(err)
	}
	if data, err := b.ReadFile("renamed/file"); err != nil || string(data) != "bytes" {
		t.Fatal(string(data), err)
	}
	if _, err := a.Lstat("tree"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := r.Move(t.Context(), filepath.Join(bPath, "renamed"), filepath.Join(bPath, "renamed", "inside")); err == nil {
		t.Fatal("moved into self")
	}
}

func TestMoveCopyFailureCleanup(t *testing.T) {
	// Exercise the real staging and publication path even on single-volume CI.
	// Native rename of a file over a nonempty directory must fail.
	base := t.TempDir()
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("source", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("target", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("target/child", []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := root.Lstat("source")
	if err != nil {
		t.Fatal(err)
	}
	if err := moveAcrossVolumes(t.Context(), root, "source", root, "target", old); err == nil {
		t.Fatal("publication over directory succeeded")
	}
	for p, want := range map[string]string{"source": "original", "target/child": "existing"} {
		data, err := root.ReadFile(p)
		if err != nil || string(data) != want {
			t.Fatal(p, string(data), err)
		}
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := moveAcrossVolumes(ctx, root, "source", root, "new", old); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	entries, err = fs.ReadDir(root.FS(), ".")
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
}

// Opt in with an actual second mounted volume. All created files live in
// disposable directories; no pre-existing user files are used.
func TestMoveRealCrossVolume(t *testing.T) {
	other := os.Getenv("CP_MOVE_TEST_VOLUME")
	if other == "" {
		t.Skip("set CP_MOVE_TEST_VOLUME to a second volume")
	}
	base := t.TempDir()
	dest, err := os.MkdirTemp(other, "cp-move-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dest)
	// Resolve aliases (e.g. macOS /var) to match the real roots.
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	dest, err = filepath.EvalSymlinks(dest)
	if err != nil {
		t.Fatal(err)
	}
	a, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := os.OpenRoot(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	r, err := New([]*os.Root{a, b}, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.WriteFile("probe", []byte("cross-device"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := renameBetweenRoots(t.Context(), a, "probe", b, "probe"); !isCrossDevice(err) {
		t.Fatalf("test requires two distinct volumes: %v", err)
	}
	if err := a.MkdirAll("tree/nested", 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.WriteFile("tree/nested/file", []byte{0, 255, 10}, 0600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := a.Symlink("nested/file", "tree/link"); err != nil {
			t.Fatal(err)
		}
		if err := a.Symlink("missing", "tree/dangling"); err != nil {
			t.Fatal(err)
		}
	}
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	accessed := stamp.Add(-time.Hour)
	if err := a.Chtimes("tree/nested/file", accessed, stamp); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"probe", "tree"} {
		if err := r.Move(t.Context(), filepath.Join(base, name), filepath.Join(dest, name)); err != nil {
			t.Fatal(name, err)
		}
		if _, err := a.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(name, err)
		}
	}
	if runtime.GOOS != "windows" {
		for name, want := range map[string]string{"tree/link": "nested/file", "tree/dangling": "missing"} {
			got, err := b.Readlink(name)
			if err != nil || got != want {
				t.Fatal(name, got, err)
			}
		}
	}
	info, _, actualAccess, err := metadata(b, "tree/nested/file")
	if err != nil || !info.ModTime().Equal(stamp) || !actualAccess.Equal(accessed) {
		t.Fatalf("copied timestamp mismatch: %v / %v / %v", info, actualAccess, err)
	}
	data, err := b.ReadFile("tree/nested/file")
	if err != nil || string(data) != "\x00\xff\n" {
		t.Fatal(data, err)
	}
	info, err = b.Stat("tree/nested/file")
	if err != nil || !info.ModTime().Equal(stamp) {
		t.Fatal(info, err)
	}
	data, err = b.ReadFile("probe")
	if err != nil || string(data) != "cross-device" {
		t.Fatal(data, err)
	}
	entries, err := fs.ReadDir(b.FS(), ".")
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
}
