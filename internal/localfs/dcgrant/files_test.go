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
	for _, path := range []string{"invalid", "long", ".", "missing", outside} {
		if got, err := single.ReadFile(t.Context(), path, 0, nil); err == nil || got != "" {
			t.Errorf("accepted %s", path)
		}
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
