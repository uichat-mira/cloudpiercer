package localfs

import (
	"errors"
	"io"
	"os"
	"syscall"
	"testing"
)

func TestDarwinMetadataFailureKeepsOriginal(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("before", []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	old, err := root.Stat("before")
	if err != nil {
		t.Fatal(err)
	}
	src, err := root.OpenFile("before", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}
	wrote := false
	err = stage(t.Context(), root, "before", old, true, func(tmp *os.File) error {
		// The real libc call must report the invalid descriptor, not panic,
		// suppress the failure, or publish a file missing its metadata.
		return copyDarwinMetadata(src, tmp)
	}, nil, func(w io.Writer) error {
		wrote = true
		_, err := io.WriteString(w, "new")
		return err
	})
	if !(errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EBADF)) || wrote {
		t.Fatalf("metadata failure: %v, wrote=%v", err, wrote)
	}
	current, err := root.Stat("before")
	if err != nil || !os.SameFile(old, current) {
		t.Fatal("original replaced", err)
	}
	data, err := root.ReadFile("before")
	if err != nil || string(data) != "original" {
		t.Fatal(string(data), err)
	}
	entries, err := os.ReadDir(root.Name())
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}
