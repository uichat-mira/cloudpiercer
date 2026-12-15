package localfs

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
)

func TestAtomicModeFailure(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("target", []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.Chmod("target", 0644); err != nil {
		t.Fatal(err)
	}
	old, err := root.Stat("target")
	if err != nil {
		t.Fatal(err)
	}
	for _, cause := range []error{io.ErrShortWrite, context.Canceled, os.ErrClosed} {
		ctx, cancel := context.WithCancel(t.Context())
		err := stage(ctx, root, "target", old, true, nil, nil, func(w io.Writer) error {
			if _, err := w.Write([]byte("new")); err != nil {
				return err
			}
			switch cause {
			case context.Canceled:
				cancel()
				return nil
			case os.ErrClosed:
				// Real descriptor failure during metadata preparation.
				return w.(*os.File).Close()
			default:
				return cause
			}
		})
		cancel()
		if !errors.Is(err, cause) {
			t.Fatalf("got %v, want %v", err, cause)
		}
		after, err := root.Stat("target")
		if err != nil || after.Mode() != 0644 || !os.SameFile(old, after) || !after.ModTime().Equal(old.ModTime()) {
			t.Fatalf("changed: %v %v", after, err)
		}
		data, err := root.ReadFile("target")
		if err != nil || string(data) != "old" {
			t.Fatalf("got %q %v", data, err)
		}
		entries, err := os.ReadDir(root.Name())
		if err != nil || len(entries) != 1 {
			t.Fatalf("temporary files: %v %v", entries, err)
		}
		t.Logf("%v: 0644 retained, original unchanged, no temporary file", cause)
	}
}

// A failed native metadata copy must not publish the already staged payload.
func TestLinuxMetadataFailureKeepsOriginal(t *testing.T) {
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
	err = stage(t.Context(), root, "before", old, true, nil, func(tmp *os.File) error {
		return copyLinuxEditMetadata(src, tmp, old)
	}, func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err })
	if err == nil {
		t.Fatal("invalid source descriptor accepted")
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
