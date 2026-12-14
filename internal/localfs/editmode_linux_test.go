package localfs

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"golang.org/x/sys/unix"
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
	for _, cause := range []error{io.ErrShortWrite, context.Canceled, errors.ErrUnsupported} {
		ctx, cancel := context.WithCancel(t.Context())
		err := stage(ctx, root, "target", old, true, nil, func(w io.Writer) error {
			if _, err := w.Write([]byte("new")); err != nil {
				return err
			}
			switch cause {
			case context.Canceled:
				cancel()
				return nil
			case errors.ErrUnsupported:
				// Simulate metadata on the staging inode before permission copy.
				return unix.Fsetxattr(int(w.(*os.File).Fd()), "user.rel017", []byte("fixture"), 0)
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
