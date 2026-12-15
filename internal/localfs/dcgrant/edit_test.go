//go:build linux || darwin || windows

package dcgrant_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

// Reuse the recorded DC handler calls directly, including all original bytes.
func TestEditExactOracle(t *testing.T) { checkEditOracle(t, false) }
func TestEditFuzzyOracle(t *testing.T) { checkEditOracle(t, true) }

func checkEditOracle(t *testing.T, suggest bool) {
	z, err := zip.OpenReader("../../../docs/evidence/rel014/linux-edit-evidence.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	data, err := fs.ReadFile(&z.Reader, "rel014-evidence/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != "cd5bd2eb1df5600a7ce3670ae7d59534b92204336f4fb449bf2bdfbd0b972c35" {
		t.Fatal("unexpected REL-014 fixture")
	}
	var corpus struct {
		Commit string
		Cases  []struct {
			Source, Filename string
			Ordinal          int
			Request          struct {
				Old   string   `json:"old_string"`
				New   string   `json:"new_string"`
				Count *float64 `json:"expected_replacements"`
			}
			Before   []byte `json:"before_base64"`
			After    []byte `json:"after_base64"`
			Expected struct {
				Returned *struct {
					Content []struct{ Type, Text string }
					IsError json.RawMessage
				}
				Threw *struct{ Name, Message string }
			}
		}
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	if corpus.Commit != "d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b" || len(corpus.Cases) != 21 {
		t.Fatal("unexpected DC revision or row count")
	}
	for _, row := range corpus.Cases {
		group := strings.TrimSuffix(strings.TrimPrefix(row.Source, "test/test-edit-block-"), ".js")
		t.Run(fmt.Sprintf("%s/%02d", group, row.Ordinal), func(t *testing.T) {
			g, root := directoryGrant(t, "edit_block")
			if !filepath.IsLocal(row.Filename) {
				t.Fatal(row.Filename)
			}
			seed(t, root, row.Filename, string(row.Before))
			path := filepath.Join(root, row.Filename)
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			a := row.Request
			edit := g.EditBlockExact
			if suggest {
				edit = g.EditBlock
			}
			got, callErr := edit(t.Context(), row.Filename, a.Old, a.New, a.Count)
			checkEditedFile(t, path, row.After, before, bytes.Equal(row.Before, row.After))

			if ex := row.Expected.Threw; ex != nil {
				if ex.Name != "ZodError" || !errors.Is(callErr, fs.ErrInvalid) || got != (dcgrant.EditResult{}) ||
					!strings.Contains(ex.Message, "Must provide either (old_string + new_string) or (range + content)") {
					t.Fatalf("validation: %+v %v", got, callErr)
				}
				t.Log("empty search: ZodError -> invalid argument, unchanged")
				return
			}
			r := row.Expected.Returned
			if callErr != nil || r == nil || len(r.Content) != 1 || r.Content[0].Type != "text" || r.IsError != nil {
				t.Fatalf("unexpected response: %+v %v", r, callErr)
			}
			want := strings.ReplaceAll(r.Content[0].Text, "{FILE}", row.Filename)
			switch {
			case strings.HasPrefix(want, "Search content not found"):
				if suggest {
					stable, _, found := strings.Cut(want, " (Fuzzy search completed in {MS}ms)")
					if !found || got != (dcgrant.EditResult{Text: stable}) {
						t.Fatalf("suggestion: %+v, want %q", got, stable)
					}
					t.Logf("unchanged, stable text identical: %q", got.Text)
					return
				}
				if !got.NeedsFuzzy || got.Replacements != 0 || got.Text != "Search content not found in "+row.Filename+"." {
					t.Fatalf("expected fuzzy handoff, got %+v", got)
				}
				t.Log("no exact match: unchanged, DC fuzzy response deferred")
			case strings.HasPrefix(want, "Expected "):
				if got.NeedsFuzzy || got.Replacements != 0 || got.Text != want {
					t.Fatalf("count mismatch: %+v want %q", got, want)
				}
				t.Log("count mismatch: identical text, unchanged")
			default:
				if got.NeedsFuzzy || a.Count == nil || float64(got.Replacements) != *a.Count || got.Text != want {
					t.Fatalf("replacement: %+v want %q", got, want)
				}
				t.Logf("exact x%d: identical preview and file bytes", got.Replacements)
			}
		})
	}
}

func checkEditedFile(t *testing.T, path string, want []byte, before fs.FileInfo, unchanged bool) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("file: %v, got %d bytes, want %d", err, len(got), len(want))
	}
	if unchanged {
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
			t.Fatalf("unexpected write: %v -> %v, %v", before, after, err)
		}
	}
}

func TestEditExactText(t *testing.T) {
	for _, tc := range []struct {
		name, input, search, replacement, output string
	}{
		{"delete", "空", "空", "", ""},
		{"literal", "\ufeffa.*🙂e\u0301", ".*🙂", "$1", "\ufeffa$1e\u0301"},
		{"combining", "🙂穿云e\u0301é", "e\u0301", "⭐", "🙂穿云⭐é"},
		{"CR first", "a\rb\rc\nd", "a\r\nb", "x\ny", "x\ry\rc\nd"},
		{"CRLF first", "a\r\nb\nc\rd", "a\rb", "x\ny", "x\r\ny\nc\rd"},
		{"no separator", "a", "a", "x\ry\r\n", "x\ny\n"},
		{"overlap", "🙂🙂🙂", "🙂🙂", "x", "x🙂"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, root := directoryGrant(t, "edit_block")
			seed(t, root, "input.txt", tc.input)
			got, err := g.EditBlockExact(t.Context(), "input.txt", tc.search, tc.replacement, nil)
			n := strings.Count(tc.output, "\n") + 1
			preview := fmt.Sprintf("[Reading %d lines from start (total: %d lines, 0 remaining)]\n\n%s", n, n, tc.output)
			if err != nil || got != (dcgrant.EditResult{Text: preview, Replacements: 1}) {
				t.Fatalf("got %+v %v, want %q", got, err, preview)
			}
			checkEditedFile(t, filepath.Join(root, "input.txt"), []byte(tc.output), nil, false)
		})
	}
}

func TestEditExactRefusal(t *testing.T) {
	g, root := directoryGrant(t, "edit_block")
	const input = "éé"
	seed(t, root, "file.txt", input)
	path := filepath.Join(root, "file.txt")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		search string
		count  *float64
		prefix string
		fuzzy  bool
	}{
		{"é", nil, "Expected 1 occurrences but found 2", false},
		{"é", new(0.0), "Expected 0 occurrences but found 2", false},
		{"é", new(1.5), "Expected 1.5 occurrences but found 2", false},
		{"e\u0301", nil, "Search content not found", true},
		{"É", nil, "Search content not found", true},
	} {
		got, err := g.EditBlockExact(t.Context(), "file.txt", tc.search, "x", tc.count)
		if err != nil || got.Replacements != 0 || got.NeedsFuzzy != tc.fuzzy || !strings.HasPrefix(got.Text, tc.prefix) {
			t.Fatalf("got %+v %v, want %q", got, err, tc.prefix)
		}
		checkEditedFile(t, path, []byte(input), before, true)
	}
}

func TestEditExactFailure(t *testing.T) {
	g, root := directoryGrant(t, "edit_block")
	other, otherRoot := directoryGrant(t, "read_file", "write_file")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name, input, search, replacement string
		want                             error
	}{
		{"invalid.txt", "a\xff", "a", "b", errors.ErrUnsupported},
		{"embedded-nul.txt", "a\x00", "a", "b", errors.ErrUnsupported},
		{"new.txt", "a", "a", "\x00", errors.ErrUnsupported},
		{"invalid-old.txt", "a", "\xff", "b", errors.ErrUnsupported},
		{"empty.txt", "a", "", "b", fs.ErrInvalid},
		{"report.DOCX", "a", "a", "b", errors.ErrUnsupported},
		{"sheet.xlsx", "a", "a", "b", errors.ErrUnsupported},
		{"group-write.txt", "a", "a", "b", errors.ErrUnsupported},
		{"executable", "a", "a", "b", errors.ErrUnsupported},
		{"argument.txt", "a", "a", strings.Repeat("x", 1<<20+1), localfs.ErrFileLimit},
		{"preview.txt", "ax", "a", strings.Repeat("x", 1<<20), localfs.ErrFileLimit},
		{"expansion.txt", strings.Repeat("a", 17), "a", strings.Repeat("x", 1<<20), localfs.ErrFileLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed(t, root, tc.name, tc.input)
			path := filepath.Join(root, tc.name)
			if mode := map[string]fs.FileMode{"group-write.txt": 0664, "executable": 0700}[tc.name]; mode != 0 {
				if runtime.GOOS == "windows" {
					t.Skip("POSIX group and execute bits are not Windows attributes")
				}
				if err := os.Chmod(path, mode); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := g.EditBlockExact(t.Context(), tc.name, tc.search, tc.replacement, new(float64(strings.Count(tc.input, tc.search))))
			if !errors.Is(err, tc.want) || got != (dcgrant.EditResult{}) {
				t.Fatalf("got %+v %v, want %v", got, err, tc.want)
			}
			checkEditedFile(t, path, []byte(tc.input), before, true)
		})
	}
	seed(t, otherRoot, "plain.txt", "a")
	seed(t, root, "plain.txt", "a")
	for _, tc := range []struct {
		grant *dcgrant.Grant
		ctx   context.Context
		path  string
		want  error
	}{
		{g, t.Context(), "missing.txt", fs.ErrNotExist},
		{g, ctx, "plain.txt", context.Canceled},
		{other, t.Context(), "plain.txt", fs.ErrPermission},
		{g, t.Context(), filepath.Join(otherRoot, "plain.txt"), fs.ErrPermission},
	} {
		got, err := tc.grant.EditBlockExact(tc.ctx, tc.path, "a", "b", nil)
		if !errors.Is(err, tc.want) || got != (dcgrant.EditResult{}) {
			t.Fatalf("got %+v %v want %v", got, err, tc.want)
		}
	}
	for _, dir := range []string{root, otherRoot} {
		checkState(t, dir, fileCase{State: map[string]*string{"plain.txt": new("a"), "missing.txt": nil}})
	}
}

func TestEditExactConcurrent(t *testing.T) {
	g, root := directoryGrant(t, "edit_block")
	seed(t, root, "note.txt", "🙂")
	// Each serialized edit must see the previous committed bytes.
	done := make(chan error, 12)
	for range cap(done) {
		go func() {
			got, err := g.EditBlockExact(t.Context(), "note.txt", "🙂", "x🙂", nil)
			if err == nil && got.Replacements != 1 {
				err = fmt.Errorf("unexpected refusal: %+v", got)
			}
			done <- err
		}()
	}
	for range cap(done) {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	checkState(t, root, fileCase{State: map[string]*string{"note.txt": new(strings.Repeat("x", cap(done)) + "🙂")}})
}

func TestEditExactPreview(t *testing.T) {
	g, root := directoryGrant(t, "edit_block")
	// A non-BMP prefix changes the UTF-8 byte offset, not the preview lines.
	const line = "🙂\r\n"
	pad := strings.Repeat(line, 12)
	seed(t, root, "text.txt", pad+"前缀old\r\n"+pad)
	got, err := g.EditBlockExact(t.Context(), "text.txt", "old", "一\n二", nil)
	context := strings.Repeat(line, 10)
	want := "[Reading 22 lines from line 2 (total: 27 lines, 3 remaining)]\n\n" + context + "前缀一\r\n二\r\n" + strings.TrimSuffix(context, "\n")
	if err != nil || got.Text != want || got.Replacements != 1 {
		t.Fatalf("got %+v %v, want %q", got, err, want)
	}
	checkEditedFile(t, filepath.Join(root, "text.txt"), []byte(pad+"前缀一\r\n二\r\n"+pad), nil, false)
}
