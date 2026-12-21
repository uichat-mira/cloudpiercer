//go:build linux || darwin || windows

package dcgrant_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fileCase struct {
	Name string
	Args struct {
		Path, Content, Source, Destination string
		Paths                              []string
		Offset                             int
		Length                             *int
		Mode                               *string
	}
	Result struct {
		Content []struct{ Type, Text string }
		IsError *bool
	}
	State map[string]*string
}

func fileCases(t *testing.T, group string, count int) []fileCase {
	t.Helper()
	f, err := os.Open("../../../docs/evidence/rel016/" + group + ".jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows []fileCase
	d := json.NewDecoder(f)
	for {
		var row fileCase
		if err := d.Decode(&row); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	if len(rows) != count {
		t.Fatalf("%s: got %d cases, want %d", group, len(rows), count)
	}
	return rows
}

func seed(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestReadOracle(t *testing.T) {
	g, root := directoryGrant(t, "read_file", "read_multiple_files")
	seed(t, root, "mixed.txt", "lf\ncrlf\r\ncr\rblank next\n\nlast\r")
	seed(t, root, "empty.txt", "")
	seed(t, root, "note.txt", "穿云🙂\r\nB")
	seed(t, root, "wide.txt", "\xff\xfe\x7f\x7a\x91\x4e\x3d\xd8\x42\xde\r\x00\n\x00B\x00")
	seed(t, root, "large.txt", strings.Repeat("x\r", 5500000)+"甲\r乙\r丙\r")
	for i, row := range fileCases(t, "read", 14) {
		var got, want []string
		var err error
		a := row.Args
		switch row.Name {
		case "handleReadFile":
			var s string
			s, err = g.ReadFile(t.Context(), a.Path, a.Offset, a.Length)
			got = []string{s}
		case "handleReadMultipleFiles":
			got, err = g.ReadMultipleFiles(t.Context(), a.Paths)
		default:
			t.Fatal(row.Name)
		}
		for _, item := range row.Result.Content {
			if item.Type != "text" {
				t.Fatal(item.Type)
			}
			want = append(want, strings.ReplaceAll(item.Text, ", stat '<WORK>/missing.txt'", ""))
		}
		if err != nil || row.Result.IsError != nil || !slices.Equal(got, want) {
			t.Fatalf("row %d got %q %v want %q", i+1, got, err, want)
		}
	}
}

func TestReadScope(t *testing.T) {
	g, root := directoryGrant(t, "read_multiple_files")
	seed(t, root, "note", strings.Repeat("x\n", 1001))
	outside := t.TempDir()
	if _, err := g.ReadFile(t.Context(), "note", 0, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	got, err := g.ReadMultipleFiles(t.Context(), []string{outside, "note"})
	if err != nil || len(got) != 2 || !strings.Contains(got[0], "Error -") || strings.Contains(got[0], outside) || !strings.Contains(got[1], "1000 lines from start (total: 1001 lines, 1 remaining)") {
		t.Fatalf("%q %v", got, err)
	}
	single, root := directoryGrant(t, "read_file")
	seed(t, root, "invalid", "\xff\x00")
	seed(t, root, "long", strings.Repeat("x", 1<<20+1))
	for _, path := range []string{"invalid", ".", "missing", outside} {
		if got, err := single.ReadFile(t.Context(), path, 0, nil); err == nil || got != "" {
			t.Errorf("accepted %s", path)
		}
	}
	if got, err := single.ReadFile(t.Context(), "long", 0, nil); err != nil || !strings.HasSuffix(got, strings.Repeat("x", 1<<20+1)) {
		t.Fatal("long read", err)
	}
	if _, err := single.ReadMultipleFiles(t.Context(), nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := g.ReadMultipleFiles(ctx, []string{"note"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func checkState(t *testing.T, root string, row fileCase) {
	t.Helper()
	for name, want := range row.State {
		if !filepath.IsLocal(name) {
			t.Fatal(name)
		}
		data, err := os.ReadFile(filepath.Join(root, name))
		if want == nil {
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("%s still exists: %v", name, err)
			}
		} else if err != nil || string(data) != *want {
			t.Fatalf("%s: %q %v, want %q", name, data, err, *want)
		}
	}
}

func TestWriteOracle(t *testing.T) {
	g, root := directoryGrant(t, "write_file")
	for i, row := range fileCases(t, "write", 10) {
		a := row.Args
		text, err := g.WriteFile(t.Context(), a.Path, a.Content, a.Mode)
		if row.Name != "handleWriteFile" || len(row.Result.Content) != 1 {
			t.Fatal(row)
		}
		want := row.Result.Content[0].Text
		if row.Result.IsError == nil {
			if err != nil || text != want {
				t.Fatalf("row %d: %q %v want %q", i+1, text, err, want)
			}
		} else if err == nil || text != "" || !("Error: "+err.Error() == want || strings.HasPrefix(want, "Error: ENOENT:") && errors.Is(err, fs.ErrNotExist)) {
			t.Fatalf("row %d error: %q %v want %q", i+1, text, err, want)
		}
		checkState(t, root, row)
	}
}

func TestWriteScope(t *testing.T) {
	g, root := directoryGrant(t, "write_file")
	seed(t, root, "note", "initial")
	seed(t, root, "binary", "\x00\xff")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx              context.Context
		path, body, mode string
	}{
		{ctx, "note", "changed", "rewrite"}, {t.Context(), "note", "changed", ""}, {t.Context(), "note", "\x00", "append"},
		{t.Context(), "binary", "changed", "rewrite"}, {t.Context(), ".", "x", "rewrite"},
		{t.Context(), "note", strings.Repeat("x", 1<<20+1) + "\x00", "rewrite"},
	} {
		if got, err := g.WriteFile(tc.ctx, tc.path, tc.body, &tc.mode); err == nil || got != "" {
			t.Errorf("accepted %q", tc.path)
		}
	}
	outside := t.TempDir()
	if _, err := g.WriteFile(t.Context(), filepath.Join(outside, "new"), "x", nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	other, _ := directoryGrant(t, "read_file")
	if _, err := other.WriteFile(t.Context(), "note", "x", nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	checkState(t, root, fileCase{State: map[string]*string{"note": new("initial"), "binary": new("\x00\xff")}})
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
}

func TestWriteConcurrentAppend(t *testing.T) {
	g, root := directoryGrant(t, "write_file")
	done := make(chan error, 16)
	for range cap(done) {
		go func() { _, err := g.WriteFile(t.Context(), "log", "x", new("append")); done <- err }()
	}
	for range cap(done) {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	checkState(t, root, fileCase{State: map[string]*string{"log": new(strings.Repeat("x", cap(done)))}})
}

func TestMoveOracle(t *testing.T) {
	g, root := directoryGrant(t, "move_file")
	if err := os.Mkdir(filepath.Join(root, "out"), 0700); err != nil {
		t.Fatal(err)
	}
	seed(t, root, "foo.txt", "穿云\r\nB")
	seed(t, root, "existing.txt", "old")
	for i, row := range fileCases(t, "move", 6) {
		a := row.Args
		got, err := g.MoveFile(t.Context(), a.Source, a.Destination)
		if row.Name != "handleMoveFile" || len(row.Result.Content) != 1 {
			t.Fatal(row)
		}
		want := row.Result.Content[0].Text
		if row.Result.IsError == nil {
			if err != nil || got != want {
				t.Fatalf("row %d: %q %v want %q", i+1, got, err, want)
			}
		} else if !errors.Is(err, fs.ErrNotExist) || got != "" || !strings.HasPrefix(want, "Error: ENOENT:") {
			t.Fatalf("row %d: %q %v", i+1, got, err)
		}
		if i == 0 {
			// Check spelling through the directory, including on case-insensitive volumes.
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			if slices.Contains(names, "foo.txt") || !slices.Contains(names, "Foo.txt") {
				t.Fatal(names)
			}
			delete(row.State, "foo.txt")
		}
		checkState(t, root, row)
	}
}

func TestMoveScope(t *testing.T) {
	g, root := directoryGrant(t, "move_file")
	outside := t.TempDir()
	seed(t, root, "note", "here")
	seed(t, outside, "other", "there")
	for _, pair := range [][2]string{{"note", filepath.Join(outside, "other")}, {filepath.Join(outside, "other"), "note"}, {"note", "."}, {".", "note"}} {
		if got, err := g.MoveFile(t.Context(), pair[0], pair[1]); err == nil || got != "" || strings.Contains(err.Error(), outside) {
			t.Fatalf("%q %v", got, err)
		}
	}
	other, _ := directoryGrant(t, "write_file")
	if _, err := other.MoveFile(t.Context(), "note", "new"); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := g.MoveFile(ctx, "note", "new"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	checkState(t, root, fileCase{State: map[string]*string{"note": new("here"), "new": nil}})
	checkState(t, outside, fileCase{State: map[string]*string{"other": new("there")}})
	archive := filepath.Join(filepath.Dir(root), "archive")
	_, err := g.MoveFile(t.Context(), "note", filepath.Join(archive, "new"))
	if err != nil {
		t.Fatal(err)
	}
	checkState(t, root, fileCase{State: map[string]*string{"note": nil}})
	checkState(t, archive, fileCase{State: map[string]*string{"new": new("here")}})
	// A same-volume rename between two directories of one grant also
	// preserves the original file identity when replacing a regular file.
	seed(t, root, "existing", "old")
	// File.Stat reads identity from the open handle on Windows; path Stat
	// can defer reading the file ID until after the old path has moved.
	f, err := os.Open(filepath.Join(archive, "new"))
	if err != nil {
		t.Fatal(err)
	}
	original, statErr := f.Stat()
	if err := errors.Join(statErr, f.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := g.MoveFile(t.Context(), filepath.Join(archive, "new"), "existing"); err != nil {
		t.Fatal(err)
	}
	moved, err := os.Stat(filepath.Join(root, "existing"))
	if err != nil || !os.SameFile(original, moved) {
		t.Fatal("move must rename, not copy/delete", err)
	}
	checkState(t, root, fileCase{State: map[string]*string{"existing": new("here")}})
	checkState(t, archive, fileCase{State: map[string]*string{"new": nil}})
}

func TestStreamWriteBoundary(t *testing.T) {
	g, root := directoryGrant(t, "write_file")
	path := filepath.Join(root, "note")
	for _, suffix := range []string{"界🌏", "🌏", "é", "\x00", "\xf0\x9f", "\xff"} {
		old := strings.Repeat("a", 65535) + suffix
		for _, mode := range []string{"append", "rewrite"} {
			seed(t, root, "note", old)
			_, err := g.WriteFile(t.Context(), path, "追加", &mode)
			want := old
			if suffix == "界🌏" || suffix == "🌏" || suffix == "é" {
				if err != nil {
					t.Fatal(err)
				}
				want = "追加"
				if mode == "append" {
					want = old + want
				}
			} else if !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("invalid tail %q: %v", suffix, err)
			}
			got, e := os.ReadFile(path)
			if e != nil || string(got) != want {
				t.Fatalf("%q %s: content mismatch %v", suffix, mode, e)
			}
		}
	}
}

// Ordinary writes must not replace the inode (or require a sibling hardlink).
func TestWritePreservesFileIdentity(t *testing.T) {
	g, root := directoryGrant(t, "write_file")
	path := filepath.Join(root, "note")
	if _, err := g.WriteFile(t.Context(), path, "first", nil); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"append", "rewrite"} {
		if _, err := g.WriteFile(t.Context(), path, "next", &mode); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(before, after) {
			t.Fatal("ordinary write replaced file", err)
		}
	}
}
