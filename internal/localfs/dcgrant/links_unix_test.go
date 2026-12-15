//go:build linux || darwin

package dcgrant_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Adapt DC v0.3.5 test/test-symlink-security.js's in-root and dangling
// link cases. Exercise actual file operations, not only validation.
func TestUnixLinksWithinGrant(t *testing.T) {
	f := newGrantFixture(t)
	root := filepath.Join(f.base, "workspace")
	f.cfg.Tools = []string{"read_file", "write_file", "edit_block", "create_directory", "get_file_info"}
	for _, name := range []string{"sub", "sub/deep"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	seed(t, root, "sub/note.txt", "sample")
	seed(t, root, "note.txt", "different")
	for _, tc := range []struct{ name, target string }{
		{"absolute", filepath.Join(root, "sub", "note.txt")},
		{"relative", "sub/note.txt"},
		{"dir", filepath.Join(root, "sub")},
		{"deep", "sub/deep"},
		{"chain", "deep/../note.txt"},
		{"dangling", filepath.Join(root, "sub", "new.txt")},
		{"cycle", "cycle"},
	} {
		if err := os.Symlink(tc.target, filepath.Join(root, tc.name)); err != nil {
			t.Fatal(err)
		}
	}
	g, err := f.prepare(t, root)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ctx := t.Context()
	for _, name := range []string{"absolute", "relative", "dir/note.txt", "chain"} {
		if got, err := g.ReadFile(ctx, name, 0, nil); err != nil || !strings.HasSuffix(got, "\n\nsample") {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	if got, err := g.GetFileInfo(ctx, "absolute"); err != nil || !strings.Contains(got, "isFile: true") {
		t.Errorf("metadata: %q, %v", got, err)
	}
	if _, err := g.CreateDirectory(ctx, "dir/child"); err != nil {
		t.Error(err)
	}
	if _, err := g.WriteFile(ctx, "dangling", "created", nil); err != nil {
		t.Error(err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "sub", "new.txt")); err != nil || string(got) != "created" {
		t.Errorf("dangling target: %q, %v", got, err)
	}
	if got, err := g.EditBlockExact(ctx, "absolute", "sample", "edited", nil); err != nil || got.Replacements != 1 {
		t.Errorf("edit: %+v, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "sub", "note.txt")); err != nil || string(got) != "edited" {
		t.Errorf("edited target: %q, %v", got, err)
	}
	for _, name := range []string{"absolute", "dangling"} {
		if info, err := os.Lstat(filepath.Join(root, name)); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("link replaced: %s, %v", name, err)
		}
	}
	if got, err := g.ReadFile(ctx, "cycle", 0, nil); err == nil || got != "" {
		t.Errorf("cycle: %q, %v", got, err)
	}
}

// The link itself, not its referent, is moved (DC test-move-file).
func TestUnixMoveLinkEntry(t *testing.T) {
	f := newGrantFixture(t)
	root := filepath.Join(f.base, "workspace")
	f.cfg.Tools = []string{"move_file"}
	seed(t, root, "target", "unchanged")
	for _, tc := range []struct{ name, target string }{{"link", "target"}, {"dangling", "missing"}} {
		if err := os.Symlink(tc.target, filepath.Join(root, tc.name)); err != nil {
			t.Fatal(err)
		}
	}
	g, err := f.prepare(t, root)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	for _, name := range []string{"link", "dangling"} {
		before, err := os.Readlink(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.MoveFile(t.Context(), name, name+"-moved"); err != nil {
			t.Fatal(err)
		}
		if got, err := os.Readlink(filepath.Join(root, name+"-moved")); err != nil || got != before {
			t.Fatal(got, err)
		}
		if _, err := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(root, "target")); err != nil || string(got) != "unchanged" {
		t.Fatal(got, err)
	}
}
