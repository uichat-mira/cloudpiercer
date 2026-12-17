//go:build linux || darwin || windows

package dcgrant_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

// Adapt DC v0.3.5 test-directory-creation, test-list-directory-entries and
// test-file-info-folder. See docs/evidence/rel016 for the handler results.
func directoryGrant(t *testing.T, tools ...string) (*dcgrant.Grant, string) {
	t.Helper()
	f := newGrantFixture(t)
	f.cfg.Tools = tools
	workspace := filepath.Join(f.base, "workspace")
	g, err := f.prepare(t, workspace, filepath.Join(f.base, "archive"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := g.Close(); err != nil {
			t.Error(err)
		}
	})
	return g, workspace
}

func TestCreateDirectory(t *testing.T) {
	g, root := directoryGrant(t, "create_directory")
	for _, path := range []string{"simple_dir", "nonexistent/test_dir", "nested/path/structure", "simple_dir", ".", filepath.Join(filepath.Dir(root), "archive", "other")} {
		got, err := g.CreateDirectory(t.Context(), path)
		if err != nil || got != "Successfully created directory "+path {
			t.Fatalf("%s: %q, %v", path, got, err)
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		if s, err := os.Stat(path); err != nil || !s.IsDir() {
			t.Errorf("directory %s: %v, %v", path, s, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "plain.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"plain.txt", "plain.txt/child"} {
		if got, err := g.CreateDirectory(t.Context(), path); err == nil || got != "" {
			t.Errorf("collision: %q, %v", got, err)
		}
	}
}

func TestListDirectory(t *testing.T) {
	g, root := directoryGrant(t, "list_directory")
	if err := os.MkdirAll(filepath.Join(root, "nested", "leaf"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"plain.txt", "nested/a.txt", "nested/leaf/b.txt"} {
		if err := os.WriteFile(filepath.Join(root, file), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	const shallow = "[DIR] nested\n[FILE] plain.txt"
	const normal = "[DIR] nested\n[FILE] nested/a.txt\n[DIR] nested/leaf\n[FILE] plain.txt"
	deep := strings.Replace(normal, "[FILE] plain.txt", "[FILE] nested/leaf/b.txt\n[FILE] plain.txt", 1)
	for _, tc := range []struct {
		path  string
		depth *float64
		want  string
	}{
		{".", nil, normal}, {root, new(1.0), shallow}, {".", new(2.0), normal}, {".", new(1.5), normal},
		{".", new(3.0), deep}, {".", new(1e12), deep}, {".", new(0.0), ""}, {".", new(-1.0), ""},
		{"plain.txt", new(0.0), "[FILE] plain.txt"},
		{"missing/path", nil, "[NOT_FOUND] path — path does not exist"},
	} {
		got, err := g.ListDirectory(t.Context(), tc.path, tc.depth)
		if err != nil || got != filepath.FromSlash(tc.want) {
			t.Errorf("list %s: %q, %v, want %q", tc.path, got, err, tc.want)
		}
	}
	for _, d := range []float64{math.NaN(), math.Inf(1)} {
		if got, err := g.ListDirectory(t.Context(), ".", &d); err == nil || got != "" {
			t.Errorf("depth %v: %q %v", d, got, err)
		}
	}
}

func TestListDirectoryLimit(t *testing.T) {
	g, root := directoryGrant(t, "list_directory")
	dir := filepath.Join(root, "many")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var files, nested []string
	for i := range 102 {
		name := fmt.Sprintf("%03d", i)
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, "[FILE] "+name)
		nested = append(nested, "[FILE] "+filepath.Join("many", name))
	}
	got, err := g.ListDirectory(t.Context(), dir, nil)
	if err != nil || got != strings.Join(files, "\n") {
		t.Fatalf("top: %q %v", got, err)
	}
	want := "[DIR] many\n" + strings.Join(nested[:100], "\n") + "\n[WARNING] many: 2 items hidden (showing first 100 of 102 total)"
	got, err = g.ListDirectory(t.Context(), ".", nil)
	if err != nil || got != want {
		t.Fatalf("nested: %q %v", got, err)
	}
}

func TestGetFileInfo(t *testing.T) {
	g, root := directoryGrant(t, "get_file_info")
	for _, name := range []string{"somedir", "icons.png", "plain.txt"} {
		path := filepath.Join(root, name)
		dir := name != "plain.txt"
		kind := "text"
		if dir {
			kind = "directory"
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, []byte("plain"), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Date(2026, 1, 2, 3, 4, 5, 678000000, time.UTC)
		if err := os.Chtimes(path, stamp.Add(-time.Hour), stamp); err != nil {
			t.Fatal(err)
		}
		s, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := g.GetFileInfo(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(got, "\n")
		if len(lines) != 8 || !strings.HasPrefix(lines[1], "created: ") {
			t.Fatalf("fields: %q", got)
		}
		if _, err := time.Parse(`"2006-01-02T15:04:05.000Z"`, strings.TrimPrefix(lines[1], "created: ")); err != nil && lines[1] != "created: null" {
			t.Fatal(err)
		}
		want := fmt.Sprintf("size: %d\n%s\nmodified: \"2026-01-02T03:04:05.678Z\"\naccessed: \"2026-01-02T02:04:05.678Z\"\nisDirectory: %t\nisFile: %t\npermissions: %03o\nfileType: %s", s.Size(), lines[1], dir, !dir, s.Mode().Perm(), kind)
		if got != want {
			t.Fatalf("info %s: %q, want %q", name, got, want)
		}
	}
	if got, err := g.GetFileInfo(t.Context(), "missing"); !errors.Is(err, fs.ErrNotExist) || got != "" || strings.Contains(err.Error(), root) {
		t.Errorf("missing: %q %v", got, err)
	}
}

func TestDirectoryGrant(t *testing.T) {
	g, root := directoryGrant(t, "create_directory", "get_file_info", "list_directory")
	other, _ := directoryGrant(t, "read_file")
	outside := t.TempDir()
	check := func(ctx context.Context, grant *dcgrant.Grant, path string, want error) {
		t.Helper()
		for _, op := range []func(context.Context, string) (string, error){grant.CreateDirectory, grant.GetFileInfo, func(ctx context.Context, s string) (string, error) { return grant.ListDirectory(ctx, s, nil) }} {
			got, err := op(ctx, path)
			if got != "" || err == nil || want != nil && !errors.Is(err, want) || strings.Contains(err.Error(), root) || strings.Contains(err.Error(), outside) {
				t.Errorf("rejection %q: %q, %v", path, got, err)
			}
		}
	}
	check(t.Context(), other, ".", fs.ErrPermission)
	check(t.Context(), g, outside, fs.ErrPermission)
	check(t.Context(), g, filepath.Join(outside, "new"), fs.ErrPermission)
	if _, err := os.Stat(filepath.Join(outside, "new")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	check(t.Context(), g, "", nil)
	check(t.Context(), g, "bad\x00name", nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	check(ctx, g, "new", context.Canceled)
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected changes %v %v", entries, err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	check(t.Context(), g, ".", fs.ErrClosed)
}

func TestDirectoryConcurrent(t *testing.T) {
	g, _ := directoryGrant(t, "create_directory", "list_directory", "get_file_info")
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if _, err := g.CreateDirectory(t.Context(), "shared/leaf"); err != nil {
				t.Error(err)
				return
			}
			if got, err := g.ListDirectory(t.Context(), "shared", nil); err != nil || got != "[DIR] leaf" {
				t.Errorf("%q %v", got, err)
			}
			if got, err := g.GetFileInfo(t.Context(), "shared/leaf"); err != nil || !strings.HasSuffix(got, "fileType: directory") {
				t.Errorf("%q %v", got, err)
			}
		})
	}
	wg.Wait()
}
