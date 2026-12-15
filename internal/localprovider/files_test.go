//go:build linux || darwin || windows

package localprovider

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadThroughSDK(t *testing.T) {
	cs, root := open(t, "read_file")
	seed(t, root, "mixed.txt", "lf\ncrlf\r\ncr\rblank next\n\nlast\r")
	seed(t, root, "empty.txt", "")
	seed(t, root, "wide.txt", "\xff\xfe\x7f\x7a\x91\x4e\x3d\xd8\x42\xde\r\x00\n\x00B\x00")
	seed(t, root, "large.txt", strings.Repeat("x\r", 5500000)+"甲\r乙\r丙\r")
	var n int
	for line := range strings.Lines(contents(t, evidence+"rel016/read.jsonl")) {
		var row struct {
			Name   string
			Args   json.RawMessage
			Result struct{ Content []struct{ Text string } }
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if row.Name == "handleReadFile" {
			n++
			got := call(t, cs, "read_file", row.Args, false)
			if len(row.Result.Content) != 1 || got != row.Result.Content[0].Text {
				t.Fatalf("read %d differs from DC", n)
			}
		}
	}
	if n != 11 {
		t.Fatal("unexpected read fixture count", n)
	}
	t.Logf("%d DC single-file text pages identical", n)
}

func TestEditsThroughSDK(t *testing.T) {
	cs, root := open(t, "edit_block", "read_file")
	z, err := zip.OpenReader(evidence + "rel014/linux-edit-evidence.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	data, err := fs.ReadFile(&z.Reader, "rel014-evidence/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Commit string
		Cases  []struct {
			Filename string
			Request  args
			Before   []byte `json:"before_base64"`
			After    []byte `json:"after_base64"`
			Expected struct {
				Returned *struct{ Content []struct{ Text string } }
				Threw    *struct{ Name string }
			}
		}
	}
	if err := json.Unmarshal(data, &corpus); err != nil || len(corpus.Cases) != 21 ||
		corpus.Commit != "d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b" {
		t.Fatal("unexpected edit corpus", err)
	}
	var matches, counts, misses, invalid int
	for i, row := range corpus.Cases {
		path := seed(t, root, row.Filename, string(row.Before))
		row.Request["file_path"] = row.Filename
		got := call(t, cs, "edit_block", row.Request, row.Expected.Threw != nil)
		if !bytes.Equal([]byte(contents(t, path)), row.After) {
			t.Fatalf("edit %d changed file bytes", i)
		}
		if ex := row.Expected.Threw; ex != nil {
			if ex.Name != "ZodError" || got != "Invalid arguments." {
				t.Fatalf("edit %d: %q", i, got)
			}
			invalid++
			continue
		}
		want := strings.ReplaceAll(row.Expected.Returned.Content[0].Text, "{FILE}", row.Filename)
		switch {
		case strings.HasPrefix(want, "Search content not found"):
			stable, _, found := strings.Cut(want, " (Fuzzy search completed in {MS}ms)")
			if !found {
				t.Fatal("missing upstream fuzzy suffix")
			}
			want = stable
			misses++
		case strings.HasPrefix(want, "Expected "):
			counts++
		default:
			matches++
		}
		if got != want {
			t.Fatalf("edit %d: %q, want %q", i, got, want)
		}
	}
	t.Logf("21 file images identical: %d previews, %d count refusals, %d read-only fuzzy suggestions, %d validation error", matches, counts, misses, invalid)
}

func TestLocalBoundaries(t *testing.T) {
	cs, root := open(t, names...)
	path := seed(t, root, "note", "first\r\nlast\r\n")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(filepath.Dir(root), "protected", "marker")
	for _, tc := range []struct {
		tool  string
		input any
	}{
		{"read_file", args{}},
		{"read_file", args{"path": marker}},
		{"read_file", args{"path": "../config.json"}},
		{"read_file", args{"path": "note", "isUrl": true}},
		{"read_file", args{"path": "file://note"}},
		{"read_file", args{"path": "note", "sheet": "data"}},
		{"read_file", args{"path": "note", "offset": 1.5}},
		{"read_file", args{"path": "note", "origin": "ui"}},
		{"read_file", args{"path": "note", "options": args{"other": true}}},
		{"read_file", args{"path": "note", "isUrl": nil}},
		{"read_file", args{"path": "note", "extra": true}},
		{"read_file", args{"Path": "note"}},
		{"read_file", json.RawMessage(`{"path":"missing","path":"note"}`)},
		{"edit_block", args{"file_path": marker, "old_string": "synthetic", "new_string": "changed"}},
		{"edit_block", args{"file_path": "note", "old_string": "first"}},
		{"edit_block", args{"file_path": "note", "old_string": "first", "new_string": nil}},
		{"edit_block", args{"file_path": "note", "old_string": "first", "new_string": "", "expected_replacements": nil}},
		{"edit_block", args{"file_path": "note", "old_string": "first", "new_string": "", "range": "A1"}},
		{"edit_block", args{"file_path": "note", "old_string": "first", "new_string": "", "content": []string{"other"}}},
		{"edit_block", args{"file_path": "note", "old_string": "first", "new_string": strings.Repeat("x", 2<<20)}},
		{"start_search", args{"path": "..", "pattern": "private"}},
		{"start_search", args{"path": ".", "pattern": "note", "ignoreCase": false}},
		{"start_search", args{"path": ".", "pattern": "note", "includeHidden": true}},
		{"start_search", args{"path": ".", "pattern": "note", "timeout_ms": 0}},
		{"start_search", args{"path": ".", "pattern": "note", "earlyTermination": true}},
		{"start_search", args{"path": ".", "pattern": "note", "maxResults": 2}},
		{"start_search", args{"path": ".", "pattern": "note", "literalSearch": true}},
		{"start_search", args{"path": ".", "pattern": "note", "searchType": "other"}},
		{"start_search", args{"path": ".", "pattern": "note", "searchType": "content", "contextLines": 6}},
		{"start_search", args{"path": ".", "pattern": "note", "searchType": "content", "filePattern": "*.md"}},
		{"start_search", args{"path": ".", "pattern": "note", "searchType": "content", "contextLines": -1}},
		{"list_searches", args{"sessionId": "private"}},
		{"get_more_search_results", args{}},
		{"stop_search", args{"SessionId": "private"}},
		{"stop_search", args{"sessionId": ""}},
	} {
		got := call(t, cs, tc.tool, tc.input, true)
		if strings.Contains(got, filepath.Dir(root)) || strings.Contains(got, "private") ||
			strings.Contains(got, "config") || strings.Contains(got, "first") {
			t.Fatalf("%s leaked request or filesystem details", tc.tool)
		}
	}
	if contents(t, marker) != "synthetic-private-marker" || contents(t, path) != "first\r\nlast\r\n" ||
		call(t, cs, "list_searches", nil, false) != "No active searches." {
		t.Fatal("rejected calls left side effects")
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("rejected edit replaced the file", err)
	}
	call(t, cs, "edit_block", args{"file_path": "note", "old_string": "first", "new_string": "", "range": "", "content": "", "options": args{}}, false)
	got := call(t, cs, "read_file", args{"path": "note", "origin": "llm", "isUrl": false, "sheet": ""}, false)
	if !strings.HasSuffix(got, "\n\n\nlast") || contents(t, path) != "\r\nlast\r\n" {
		t.Fatal("empty replacement or readback")
	}
}
