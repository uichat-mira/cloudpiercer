package dcgrant_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

func TestEditModeLinux(t *testing.T) {
	for _, mode := range []fs.FileMode{0600, 0640, 0644} {
		t.Run(fmt.Sprintf("%04o", mode), func(t *testing.T) {
			g, root := directoryGrant(t, "edit_block")
			seed(t, root, "input.txt", "hello hello")
			path := filepath.Join(root, "input.txt")
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil || before.Mode() != mode {
				t.Fatalf("setup: %v %v", before, err)
			}
			for _, query := range []string{"hello", "hello hallo"} {
				got, err := g.EditBlock(t.Context(), "input.txt", query, "never", nil)
				if err != nil || got.Replacements != 0 || got.Text == "" {
					t.Fatalf("refusal: %+v %v", got, err)
				}
				checkEditedFile(t, path, []byte("hello hello"), before, true)
			}
			got, err := g.EditBlock(t.Context(), "input.txt", "hello", "world", new(2.0))
			if err != nil || got.Replacements != 2 || !strings.HasSuffix(got.Text, "world world") {
				t.Fatalf("edit: %+v %v", got, err)
			}
			checkEditedFile(t, path, []byte("world world"), nil, false)
			after, err := os.Stat(path)
			if err != nil || after.Mode() != mode || os.SameFile(before, after) {
				t.Fatalf("replacement: %v %v", after, err)
			}
			t.Logf("before %04o, after %04o, new inode; count mismatch and fuzzy advice retained original", before.Mode(), after.Mode())
		})
	}
}

func TestEditModeUnsupportedMetadata(t *testing.T) {
	for _, name := range []string{"hardlink", "xattr", "sticky"} {
		t.Run(name, func(t *testing.T) {
			g, root := directoryGrant(t, "edit_block")
			seed(t, root, "file.txt", "old")
			path := filepath.Join(root, "file.txt")
			if err := os.Chmod(path, 0644); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "hardlink":
				if err := os.Link(path, filepath.Join(root, "second.txt")); err != nil {
					t.Fatal(err)
				}
			case "xattr":
				if err := unix.Setxattr(path, "user.rel017", []byte("fixture"), 0); err != nil {
					t.Fatal(err)
				}
			case "sticky":
				if err := os.Chmod(path, 0644|fs.ModeSticky); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := g.EditBlock(t.Context(), "file.txt", "old", "new", nil)
			if err == nil || got != (dcgrant.EditResult{}) {
				t.Fatalf("accepted %s: %+v %v", name, got, err)
			}
			checkEditedFile(t, path, []byte("old"), before, true)
			t.Logf("rejected %s, unchanged: %v", name, err)
		})
	}
}

// These modes remain unsupported by the existing Linux atomic writer.
func TestEditModeLinuxUnsupportedPermissions(t *testing.T) {
	for _, mode := range []fs.FileMode{0664, 0700} {
		t.Run(fmt.Sprintf("%04o", mode), func(t *testing.T) {
			g, root := directoryGrant(t, "edit_block")
			seed(t, root, "file.txt", "a")
			path := filepath.Join(root, "file.txt")
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := g.EditBlock(t.Context(), "file.txt", "a", "b", nil)
			if !errors.Is(err, errors.ErrUnsupported) || got != (dcgrant.EditResult{}) {
				t.Fatalf("unsupported mode: %+v %v", got, err)
			}
			checkEditedFile(t, path, []byte("a"), before, true)
		})
	}
}
