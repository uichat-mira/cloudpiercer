package localfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// Adapt the specific-directory and outside-directory expectations from
// Desktop Commander 0.3.5 test/test-allowed-directories.js. All fixtures
// including the private provider home live under one disposable directory.
func TestRoots(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(base, "workspace")
	archive := filepath.Join(base, "archive")
	home := filepath.Join(base, "private")
	for _, dir := range []string{workspace, archive, home} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "input.txt"), []byte(filepath.Base(dir)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var dirs []*os.Root
	for _, name := range []string{workspace, archive} {
		dir, err := os.OpenRoot(name)
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		dirs = append(dirs, dir)
	}
	roots, err := New(dirs, home)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("relative link inside workspace", func(t *testing.T) {
		err := os.Symlink("input.txt", filepath.Join(workspace, "alias.txt"))
		const privilegeNotHeld = syscall.Errno(1314) // Windows ERROR_PRIVILEGE_NOT_HELD
		if errors.Is(err, errors.ErrUnsupported) || errors.Is(err, fs.ErrPermission) ||
			(runtime.GOOS == "windows" && errors.Is(err, privilegeNotHeld)) {
			t.Skipf("symlink creation unavailable: %v", err)
		}
		if err != nil {
			t.Fatal(err)
		}
		f, err := roots.Open("alias.txt")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		got, err := io.ReadAll(f)
		if err != nil || string(got) != "workspace" {
			t.Fatalf("read link target %q, %v", got, err)
		}
	})
	for _, tc := range []struct{ label, name, want string }{
		{"relative", "input.txt", "workspace"},
		{"absolute", filepath.Join(archive, "input.txt"), "archive"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f, err := roots.Open(tc.name)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			got, err := io.ReadAll(f)
			if err != nil || string(got) != tc.want {
				t.Fatalf("read %q, %v, want %q", got, err, tc.want)
			}
		})
	}
	t.Run("preserve existing file", func(t *testing.T) {
		f, err := roots.CreateNew("input.txt")
		if f != nil {
			f.Close()
			t.Fatal("CreateNew returned an existing file")
		}
		if !errors.Is(err, fs.ErrExist) {
			t.Fatalf("CreateNew = %v, want file exists", err)
		}
		got, err := os.ReadFile(filepath.Join(workspace, "input.txt"))
		if err != nil || string(got) != "workspace" {
			t.Fatalf("existing file now contains %q, %v", got, err)
		}
	})
	t.Run("create", func(t *testing.T) {
		const content = "local fixture"
		f, err := roots.CreateNew("new.txt")
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := f.WriteString(content)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(workspace, "new.txt"))
		if err != nil || string(got) != content {
			t.Fatalf("created file contains %q, %v", got, err)
		}
	})
	t.Run("ungranted sibling", func(t *testing.T) {
		for _, name := range []string{filepath.Join(home, "input.txt"), "~/input.txt"} {
			f, err := roots.Open(name)
			if f != nil {
				f.Close()
			}
			if !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("Open(%q) = %v, want permission denied", name, err)
			}
		}
		dst := filepath.Join(home, "new.txt")
		f, err := roots.CreateNew(dst)
		if f != nil {
			f.Close()
		}
		if !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("CreateNew = %v, want permission denied", err)
		}
		if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("unexpected sibling entry or stat error: %v", err)
		}
	})
	t.Run("owner closes borrowed handle", func(t *testing.T) {
		if err := dirs[0].Close(); err != nil {
			t.Fatal(err)
		}
		f, err := roots.Open("input.txt")
		if f != nil {
			f.Close()
			t.Fatal("opened a file after owner closed the root")
		}
		if !errors.Is(err, fs.ErrClosed) {
			t.Fatalf("Open = %v, want closed root", err)
		}
	})
}
