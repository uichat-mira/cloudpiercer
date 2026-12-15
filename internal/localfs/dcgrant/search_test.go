//go:build linux || darwin || windows

package dcgrant_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func searchOracle(t *testing.T, root string) *json.Decoder {
	t.Helper()
	f, err := os.Open("../../../docs/evidence/rel018/linux.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	d := json.NewDecoder(f)
	var data struct{ Fixtures map[string]string }
	if err := d.Decode(&data); err != nil || len(data.Fixtures) != 5 {
		t.Fatalf("fixture manifest: %v, %v", data, err)
	}
	for name, content := range data.Fixtures {
		if !fs.ValidPath(name) {
			t.Fatalf("invalid fixture path %q", name)
		}
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestSearchFileNamesOracle(t *testing.T) {
	g, root := directoryGrant(t, "start_search")
	d := searchOracle(t, root)
	for {
		var row struct {
			Name         string
			Args         struct{ SearchType, Pattern string }
			MatchedFiles []string
		}
		if err := d.Decode(&row); err != nil {
			t.Fatalf("reading file-glob: %v", err)
		}
		if row.Name != "file-glob" {
			continue
		}
		if row.Args.SearchType != "files" || row.Args.Pattern != "*.txt" || len(row.MatchedFiles) != 4 {
			t.Fatalf("unexpected oracle: %+v", row)
		}
		got, err := g.SearchFileNames(t.Context(), root, localfs.FileQuery{Pattern: row.Args.Pattern})
		slices.Sort(got)
		slices.Sort(row.MatchedFiles)
		if err != nil || !slices.Equal(got, row.MatchedFiles) {
			t.Fatalf("got %q, %v; DC %q", got, err, row.MatchedFiles)
		}
		t.Logf("file-glob Go = DC: %q", got)
		return
	}
}

func searchLink(t *testing.T, target, link string) {
	t.Helper()
	err := os.Symlink(target, link)
	if runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(1314)) {
		t.Log("symbolic link unavailable to this user, running ordinary matches only; junctions have dedicated tests")
		return
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestSearchFileNamesPatterns(t *testing.T) {
	g, root := directoryGrant(t, "start_search")
	if err := os.Mkdir(filepath.Join(root, "folder.txt"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Note.TXT", "prefNote.txt", "folder.txt/plain.md"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("contentonly"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	searchLink(t, "Note.TXT", filepath.Join(root, "link.txt"))
	for pattern, want := range map[string][]string{
		"note.txt":    {"Note.TXT"},
		"OtE":         {"Note.TXT", "prefNote.txt"},
		"*.TXT":       {"Note.TXT", "prefNote.txt"},
		"pl*md":       {"folder.txt/plain.md"},
		"contentonly": nil,
	} {
		got, err := g.SearchFileNames(t.Context(), ".", localfs.FileQuery{Pattern: pattern})
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: got %q, %v; want %q", pattern, got, err, want)
		}
	}
}

func TestSearchFileNamesBoundaries(t *testing.T) {
	read, _ := directoryGrant(t, "read_file")
	if got, err := read.SearchFileNames(t.Context(), ".", localfs.FileQuery{Pattern: "*.txt"}); !errors.Is(err, fs.ErrPermission) || got != nil {
		t.Fatalf("missing tool grant: %q, %v", got, err)
	}
	g, root := directoryGrant(t, "start_search")
	for _, tc := range []struct {
		dir, pattern string
		want         error
	}{
		{filepath.Dir(root), "*.txt", fs.ErrPermission},
		{"subdir", "*.txt", fs.ErrNotExist},
		{".", "", fs.ErrInvalid},
		{".", strings.Repeat("a", 256), fs.ErrInvalid},
		{".", "[", fs.ErrInvalid},
	} {
		got, err := g.SearchFileNames(t.Context(), tc.dir, localfs.FileQuery{Pattern: tc.pattern})
		if !errors.Is(err, tc.want) || got != nil {
			t.Errorf("%+v: %q, %v", tc, got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := g.SearchFileNames(ctx, ".", localfs.FileQuery{Pattern: "*.txt"}); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("canceled: %q, %v", got, err)
	}
}
