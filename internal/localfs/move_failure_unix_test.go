//go:build linux || darwin

package localfs

import (
	"io/fs"
	"os"
	"testing"
)

func TestMoveUnreadableCopyCleanup(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("source", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("source/a-good", []byte("good"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("source/z-block", []byte("blocked"), 0000); err != nil {
		t.Fatal(err)
	}
	defer root.Chmod("source/z-block", 0600)
	if f, err := root.Open("source/z-block"); err == nil {
		f.Close()
		t.Skip("host user can read mode 0000")
	}
	old, err := root.Lstat("source")
	if err != nil {
		t.Fatal(err)
	}
	if err := moveAcrossVolumes(t.Context(), root, "source", root, "target", old); err == nil {
		t.Fatal("unreadable file copied")
	}
	if err := root.Chmod("source/z-block", 0600); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{"source/a-good": "good", "source/z-block": "blocked"} {
		got, err := root.ReadFile(p)
		if err != nil || string(got) != want {
			t.Fatal(p, string(got), err)
		}
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil || len(entries) != 1 || entries[0].Name() != "source" {
		t.Fatal(entries, err)
	}
}
