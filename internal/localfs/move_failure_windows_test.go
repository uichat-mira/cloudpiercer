package localfs

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// DC's Windows unreadable-source scenario holds a file without sharing.
func TestMoveLockedCopyCleanup(t *testing.T) {
	base := t.TempDir()
	root, err := os.OpenRoot(base)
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
	if err := root.WriteFile("source/z-block", []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(filepath.Join(base, "source", "z-block"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	old, err := root.Lstat("source")
	if err != nil {
		windows.CloseHandle(h)
		t.Fatal(err)
	}
	moveErr := moveAcrossVolumes(t.Context(), root, "source", root, "target", old)
	if err := windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	if moveErr == nil {
		t.Fatal("locked source was copied")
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
