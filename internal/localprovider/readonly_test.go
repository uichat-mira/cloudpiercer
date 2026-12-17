//go:build linux || darwin || windows

package localprovider

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestReadMultipleThroughSDK(t *testing.T) {
	cs, root := open(t, "read_multiple_files")
	seed(t, root, "mixed.txt", "lf\ncrlf\r\ncr\rblank next\n\nlast\r")
	seed(t, root, "empty.txt", "")
	seed(t, root, "note.txt", "穿云🙂\r\nB")
	var n int
	for line := range strings.Lines(contents(t, evidence+"rel016/read.jsonl")) {
		var row struct {
			Name   string
			Args   json.RawMessage
			Result struct {
				Content []struct{ Type, Text string }
				IsError bool
			}
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if row.Name != "handleReadMultipleFiles" {
			continue
		}
		n++
		got := callTexts(t, cs, "read_multiple_files", row.Args, false)
		if row.Result.IsError || len(got) != len(row.Result.Content) {
			t.Fatalf("batch %d: unexpected result shape", n)
		}
		for i, item := range row.Result.Content {
			// Keep ENOENT in the summary without the original host's stat path.
			want := strings.ReplaceAll(item.Text, ", stat '<WORK>/missing.txt'", "")
			if item.Type != "text" || got[i] != want {
				t.Fatalf("batch %d block %d: %q, want %q", n, i, got[i], want)
			}
		}
		t.Logf("batch %d: summary + %d ordered text blocks", n, len(got)-1)
	}
	if n != 3 {
		t.Fatalf("replayed %d of 3 DC batches", n)
	}
}

func TestDirectoryReadsThroughSDK(t *testing.T) {
	list, root := open(t, "list_directory")
	for _, name := range []string{"plain.txt", "nested/a.txt", "nested/leaf/b.txt"} {
		seed(t, root, name, "")
	}
	info, dir := open(t, "get_file_info")
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 678000000, time.UTC)
	for _, name := range []string{"somedir", "icons.png"} {
		path := filepath.Join(dir, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp.Add(-time.Hour), stamp); err != nil {
			t.Fatal(err)
		}
	}
	var lists, folders, missing int
	for line := range strings.Lines(contents(t, evidence+"rel016/linux.jsonl")) {
		var row struct {
			Handler string
			Args    args
			Result  struct {
				Content []struct{ Type, Text string }
				IsError bool
			}
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if len(row.Result.Content) != 1 || row.Result.Content[0].Type != "text" {
			t.Fatal("unexpected directory fixture")
		}
		want := row.Result.Content[0].Text
		switch row.Handler {
		case "handleListDirectory":
			lists++
			got := callTexts(t, list, "list_directory", row.Args, false)
			if row.Result.IsError || !slices.Equal(got, []string{filepath.FromSlash(want)}) {
				t.Fatalf("listing %d: %q, want %q", lists, got, want)
			}
		case "handleGetFileInfo":
			got := call(t, info, "get_file_info", row.Args, row.Result.IsError)
			if row.Result.IsError {
				if !strings.HasPrefix(want, "Error: ENOENT:") || got != "File or search not found." {
					t.Fatalf("missing file: %q", got)
				}
				missing++
				continue
			}
			folders++
			st, err := os.Stat(filepath.Join(dir, row.Args["path"].(string)))
			if err != nil {
				t.Fatal(err)
			}
			// Size, birth time and mode belong to the new filesystem.
			fields := strings.Split(want, "\n")
			fields[0] = fmt.Sprintf("size: %d", st.Size())
			fields[1] = creationField(t, got)
			fields[6] = fmt.Sprintf("permissions: %03o", st.Mode().Perm())
			if got != strings.Join(fields, "\n") {
				t.Fatalf("directory metadata differs: %q", got)
			}
		}
	}
	if lists != 8 || folders != 2 || missing != 1 {
		t.Fatalf("unexpected DC fixture counts: %d/%d/%d", lists, folders, missing)
	}
	t.Logf("%d exact listing texts, %d directory metadata results, %d sanitized ENOENT", lists, folders, missing)
}

func creationField(t *testing.T, got string) string {
	t.Helper()
	fields := strings.Split(got, "\n")
	if len(fields) != 8 || !strings.HasPrefix(fields[1], "created: ") {
		t.Fatalf("metadata fields: %q", got)
	}
	value := strings.TrimPrefix(fields[1], "created: ")
	if _, err := time.Parse(`"2006-01-02T15:04:05.000Z"`, value); err != nil && value != "null" {
		t.Fatalf("invalid creation time %q", value)
	}
	return fields[1]
}

func TestStatWithoutReadThroughSDK(t *testing.T) {
	cs, root := open(t, "get_file_info")
	path := seed(t, root, "note.txt", "opaque\r\n")
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 678000000, time.UTC)
	if err := os.Chtimes(path, stamp.Add(-time.Hour), stamp); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0000); err != nil {
			t.Fatal(err)
		}
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	got := call(t, cs, "get_file_info", args{"path": "note.txt"}, false)
	want := fmt.Sprintf("size: 8\n%s\nmodified: \"2026-01-02T03:04:05.678Z\"\naccessed: \"2026-01-02T02:04:05.678Z\"\n"+
		"isDirectory: false\nisFile: true\npermissions: %03o\nfileType: text", creationField(t, got), st.Mode().Perm())
	if got != want {
		t.Fatalf("unexpected file metadata: %q", got)
	}
	t.Logf("8 stat fields, mode %03o, no contents", st.Mode().Perm())
}

func TestIndependentReadGrants(t *testing.T) {
	requests := map[string]args{
		"read_file":           {"path": "local.txt"},
		"read_multiple_files": {"paths": []string{"local.txt"}},
		"list_directory":      {"path": "."},
		"get_file_info":       {"path": "local.txt"},
	}
	for granted := range requests {
		t.Run(granted, func(t *testing.T) {
			cs, root := open(t, granted)
			seed(t, root, "local.txt", "fixture")
			for name, input := range requests {
				if name == granted {
					continue
				}
				_, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: input})
				var rpc *jsonrpc.Error
				if !errors.As(err, &rpc) || rpc.Code != jsonrpc.CodeInvalidParams {
					t.Fatalf("expected an unregistered tool error for %s: %v", name, err)
				}
			}
		})
	}
}

func TestReadOnlyIsolation(t *testing.T) {
	a, ar := open(t, extraReads...)
	b, br := open(t, extraReads...)
	seed(t, ar, "same.txt", "first")
	other := seed(t, br, "same.txt", "second")
	seed(t, br, "only-b.txt", "other")
	seed(t, ar, "binary", "not\x00text")
	marker := filepath.Join(filepath.Dir(ar), "protected", "marker")
	got := callTexts(t, a, "read_multiple_files", args{"paths": []string{
		other, "same.txt", marker, "binary", ".", "file://local", "../config.json",
	}}, false)
	want := []string{
		"Item 1: Error - unavailable\nsame.txt: text/plain (text)\nItem 3: Error - unavailable\n" +
			"Item 4: Error - unavailable\nItem 5: Error - unavailable\nItem 6: Error - unavailable\nItem 7: Error - unavailable",
		"\n--- same.txt contents: ---\n[Reading 1 lines from start (total: 1 lines, 0 remaining)]\n\nfirst",
	}
	if !slices.Equal(got, want) {
		t.Fatal("unexpected partial result or disclosure")
	}
	for _, tool := range []string{"list_directory", "get_file_info"} {
		for _, path := range []string{br, other, marker, "../config.json"} {
			if call(t, a, tool, args{"path": path}, true) != "Access denied." {
				t.Fatal("expected sanitized denial", tool)
			}
		}
	}
	if contents(t, other) != "second" || contents(t, marker) != "synthetic-private-marker" {
		t.Fatal("read changed a fixture")
	}
	for _, tc := range []struct {
		cs      *mcp.ClientSession
		text    string
		listing string
	}{
		{a, "first", "[FILE] binary\n[FILE] same.txt"},
		{b, "second", "[FILE] only-b.txt\n[FILE] same.txt"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			t.Parallel()
			blocks := callTexts(t, tc.cs, "read_multiple_files", args{"paths": []string{"same.txt"}}, false)
			if len(blocks) != 2 || !strings.HasSuffix(blocks[1], "\n\n"+tc.text) {
				t.Fatal("wrong file contents")
			}
			if got := call(t, tc.cs, "list_directory", args{"path": ".", "origin": "llm"}, false); got != tc.listing {
				t.Fatal("wrong directory")
			}
			info := call(t, tc.cs, "get_file_info", args{"path": "same.txt"}, false)
			if !strings.HasPrefix(info, fmt.Sprintf("size: %d\n", len(tc.text))) || !strings.HasSuffix(info, "\nfileType: text") {
				t.Fatal("wrong file metadata")
			}
		})
	}
}

func TestReadOnlyRefusals(t *testing.T) {
	cs, root := open(t, extraReads...)
	seed(t, root, "a", "not in an error")
	long := strings.Repeat("x", 4097)
	for _, tc := range []struct {
		tool  string
		input any
	}{
		{"read_multiple_files", args{}},
		{"read_multiple_files", args{"paths": nil}},
		{"read_multiple_files", args{"paths": "a"}},
		{"read_multiple_files", args{"paths": []any{"a", nil}}},
		{"read_multiple_files", args{"paths": []string{"a", long}}},
		{"read_multiple_files", args{"paths": []string{"a"}, "origin": "llm"}},
		{"read_multiple_files", json.RawMessage(`{"paths":["a"],"paths":[]}`)},
		{"list_directory", args{"depth": 1}},
		{"list_directory", args{"path": ".", "depth": nil}},
		{"list_directory", args{"path": ".", "depth": 64.5}},
		{"list_directory", args{"path": ".", "depth": "2"}},
		{"list_directory", args{"path": ".", "origin": nil}},
		{"list_directory", args{"path": long}},
		{"get_file_info", args{}},
		{"get_file_info", args{"path": ""}},
		{"get_file_info", args{"path": long}},
		{"get_file_info", args{"Path": "a"}},
		{"get_file_info", args{"path": "a", "origin": "llm"}},
	} {
		if got := call(t, cs, tc.tool, tc.input, true); got != "Invalid arguments." {
			t.Fatalf("%s: %q", tc.tool, got)
		}
	}
	for _, tool := range []string{"list_directory", "get_file_info"} {
		if got := call(t, cs, tool, args{"path": "file://local"}, true); got != "Unsupported local operation or option." {
			t.Fatal(tool, got)
		}
	}
	if got := call(t, cs, "list_directory", args{"path": ".", "origin": "unknown"}, true); got != "Unsupported local operation or option." {
		t.Fatal(got)
	}
}

func TestBatchLimitsThroughSDK(t *testing.T) {
	cs, root := open(t, "read_multiple_files")
	seed(t, root, "tiny", "x")
	paths := slices.Repeat([]string{"tiny"}, 64)
	if got := callTexts(t, cs, "read_multiple_files", args{"paths": paths}, false); len(got) != 65 {
		t.Fatal("expected a summary and 64 pages")
	}
	seed(t, root, "page", strings.Repeat("y", 720<<10))
	for _, over := range [][]string{append(paths, "tiny"), {"page", "page", "page"}} {
		if got := call(t, cs, "read_multiple_files", args{"paths": over}, true); got != "Local limit exceeded." {
			t.Fatalf("expected whole-batch limit error, got %q", got)
		}
	}

	// Two full-size inputs consume the read budget, even though only their
	// first 1000 lines are displayed. The third item fails in the summary.
	large := seed(t, root, "large", strings.Repeat("x\n", 1000)+strings.Repeat("y", (16<<20)-2000))
	got := callTexts(t, cs, "read_multiple_files", args{"paths": []string{"large", "large", "tiny"}}, false)
	want := "\n--- large contents: ---\n[Reading 1000 lines from start]\n\n" + strings.Repeat("x\n", 999) + "x"
	if len(got) != 3 || got[1] != want || got[2] != want ||
		got[0] != "large: text/plain (text)\nlarge: text/plain (text)\ntiny: Error - file exceeds local size limit" {
		t.Fatal("unexpected result at the cumulative input limit")
	}
	if err := os.Truncate(large, (16<<20)+1); err != nil {
		t.Fatal(err)
	}
	seed(t, root, "long-line", strings.Repeat("z", 1<<20))
	summary := call(t, cs, "read_multiple_files", args{"paths": []string{"large", "long-line"}}, false)
	if summary != "large: Error - file exceeds local size limit\nlong-line: Error - file exceeds local size limit" {
		t.Fatal("expected only a summary for oversized file and page")
	}
	t.Log("64/65 paths, 2 MiB output refusal, 2 x 16 MiB input, per-file and per-page refusals")
}

func TestDirectoryLimitsThroughSDK(t *testing.T) {
	cs, root := open(t, "list_directory")
	if got := callTexts(t, cs, "list_directory", args{"path": "."}, false); !slices.Equal(got, []string{""}) {
		t.Fatal("expected one empty directory result")
	}
	var top, nested []string
	for i := range 101 {
		name := fmt.Sprintf("%03d", i)
		seed(t, root, filepath.Join("many", name), "")
		top = append(top, "[FILE] "+name)
		nested = append(nested, "[FILE] "+filepath.Join("many", name))
	}
	if got := call(t, cs, "list_directory", args{"path": "many"}, false); got != strings.Join(top, "\n") {
		t.Fatal("top-level listing truncated")
	}
	want := "[DIR] many\n" + strings.Join(nested[:100], "\n") + "\n[WARNING] many: 1 items hidden (showing first 100 of 101 total)"
	if got := call(t, cs, "list_directory", args{"path": ".", "depth": 64}, false); got != want {
		t.Fatal("nested listing limit or order")
	}
}
