//go:build linux || darwin || windows

package localfs

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
)

func TestAtomicFailure(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("existing", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"existing", "new"} {
		for _, cause := range []error{io.ErrShortWrite, context.Canceled} {
			ctx, cancel := context.WithCancel(t.Context())
			old, err := root.Lstat(path)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			err = stage(ctx, root, path, old, false, nil, nil, func(w io.Writer) error {
				if _, err := w.Write([]byte("partial")); err != nil {
					return err
				}
				if cause == context.Canceled {
					cancel()
					return nil
				}
				return cause
			})
			cancel()
			if !errors.Is(err, cause) {
				t.Fatalf("got %v, want %v", err, cause)
			}
			b, err := root.ReadFile("existing")
			if err != nil || string(b) != "original" {
				t.Fatalf("%q %v", b, err)
			}
			entries, err := os.ReadDir(root.Name())
			if err != nil || len(entries) != 1 {
				t.Fatalf("uncommitted entries %v %v", entries, err)
			}
		}
	}
}

func TestMetadataRefusalPrecedesPayload(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("before", []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := root.Lstat("before")
	if err != nil {
		t.Fatal(err)
	}
	checked, wrote := false, false
	err = stage(t.Context(), root, "before", old, true, func(tmp *os.File) error {
		checked = true
		info, err := tmp.Stat()
		if err != nil || info.Size() != 0 {
			t.Fatal("staging file was not empty", err)
		}
		return errors.ErrUnsupported
	}, nil, func(w io.Writer) error {
		wrote = true
		_, err := io.WriteString(w, "replacement")
		return err
	})
	if !errors.Is(err, errors.ErrUnsupported) || !checked || wrote {
		t.Fatal("unexpected staging order", err)
	}
	current, err := root.Stat("before")
	if err != nil || !os.SameFile(old, current) {
		t.Fatal("original replaced", err)
	}
	data, err := root.ReadFile("before")
	if err != nil || string(data) != "unchanged" {
		t.Fatal(data, err)
	}
	files, err := os.ReadDir(root.Name())
	if err != nil || len(files) != 1 {
		t.Fatal("staging artifact retained", files, err)
	}
}
