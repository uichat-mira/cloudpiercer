//go:build linux || darwin || windows

package dcgrant_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

// Run this same public entry point on a local temporary volume on each OS.
// It needs only synthetic files, with no upstream tool or process.
func TestPortableGrantRoundTrip(t *testing.T) {
	g, root := directoryGrant(t, append([]string{"create_directory", "list_directory", "read_file", "get_file_info", "write_file", "edit_block", "move_file"}, searchTools...)...)
	ctx := t.Context()
	const folder = "资料/box A"
	const src = folder + "/start.txt"
	const dst = folder + "/moved.txt"
	const before = "前\r\nNote A 🙂\r\n后\r\n"
	const after = "前\r\nNote B 🙂\r\n后\r\n"
	if _, err := g.CreateDirectory(ctx, folder); err != nil {
		t.Fatal(err)
	}
	if _, err := g.WriteFile(ctx, filepath.FromSlash(src), before, nil); err != nil {
		t.Fatal(err)
	}
	if text, err := g.ReadFile(ctx, filepath.Join(root, src), 0, nil); err != nil || !strings.HasSuffix(text, "\n\n前\nNote A 🙂\n后") {
		t.Fatalf("normalized read %q, %v", text, err)
	}
	if r, err := g.EditBlock(ctx, src, "Note A", "Note B", nil); err != nil || r.Replacements != 1 {
		t.Fatal("edit", r, err)
	}
	if _, err := g.MoveFile(ctx, src, filepath.FromSlash(dst)); err != nil {
		t.Fatal(err)
	}
	if info, err := g.GetFileInfo(ctx, dst); err != nil || !strings.Contains(info, "isFile: true") ||
		(runtime.GOOS == "android" && !strings.Contains(info, "created: null\n")) {
		t.Fatal(info, err)
	}
	if list, err := g.ListDirectory(ctx, folder, nil); err != nil || list != "[FILE] moved.txt" {
		t.Fatal(list, err)
	}
	if got, err := g.ReadBase64(ctx, dst); err != nil || got.Size != len(after) || got.Data != base64.StdEncoding.EncodeToString([]byte(after)) {
		t.Fatal("edited bytes or line endings changed", got, err)
	}
	if n, err := g.ReplaceBase64(ctx, "sample.bin", "AAH/"); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	if r, err := g.ReadBase64(ctx, "sample.bin"); err != nil || r.Data != "AAH/" || r.Size != 3 {
		t.Fatal(r, err)
	}
	beforeSearch, err := os.Stat(filepath.Join(root, dst))
	if err != nil {
		t.Fatal(err)
	}
	if names, err := g.SearchFileNames(ctx, root, localfs.FileQuery{Pattern: "*.txt"}); err != nil || !slices.Equal(names, []string{dst}) {
		t.Fatal(names, err)
	}
	q := localfs.TextQuery{Pattern: "note b", FilePattern: "*.txt", ContextLines: new(1)}
	run, err := g.BeginTextSearch(ctx, ".", q)
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Wait(); err != nil {
		t.Fatal(err)
	}
	first, err := g.GetMoreSearchResults(ctx, run.ID, 0, new(2))
	if err != nil || !first.IsComplete || first.TotalMatches != 1 || first.TotalResults != 3 || first.ReturnedCount != 2 || !first.HasMoreResults ||
		len(first.Rows) != 2 || !first.Rows[0].Context || first.Rows[0].Match != "前" || first.Rows[1].Line != 2 || first.Rows[1].File != dst ||
		first.Rows[1].Context || first.Rows[1].Match != "Note B" {
		t.Fatal(first, err)
	}
	next, err := g.GetMoreSearchResults(ctx, run.ID, 2, new(2))
	if err != nil || next.ReturnedCount != 1 || next.HasMoreResults || len(next.Rows) != 1 || !next.Rows[0].Context || next.Rows[0].Match != "后" {
		t.Fatal(next, err)
	}
	if err := g.StopSearch(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if ids, err := g.ListSearches(ctx); err != nil || !slices.Equal(ids, []string{run.ID}) {
		t.Fatal(ids, err)
	}
	final, err := os.Stat(filepath.Join(root, dst))
	if err != nil || !os.SameFile(beforeSearch, final) || !final.ModTime().Equal(beforeSearch.ModTime()) {
		t.Fatal("search changed entry", err)
	}
	if got, err := os.ReadFile(filepath.Join(root, dst)); err != nil || string(got) != after {
		t.Fatal("search changed bytes", err)
	}
	t.Logf("%s/%s: authorized Unicode path, CRLF edit, bytes, move, search 1 match / 3 rows / pages 2+1, unchanged file", runtime.GOOS, runtime.GOARCH)
}

func TestPortableGrantBoundaries(t *testing.T) {
	g, root := directoryGrant(t, "read_file", "start_search")
	ctx := t.Context()
	seed(t, root, "local.txt", "sample")
	sibling := root + "-other"
	if err := os.Mkdir(sibling, 0700); err != nil {
		t.Fatal(err)
	}
	seed(t, sibling, "note.txt", "outside")
	for _, path := range []string{filepath.Join(sibling, "note.txt"), "../workspace-other/note.txt", "~/note.txt"} {
		if text, err := g.ReadFile(ctx, path, 0, nil); !errors.Is(err, fs.ErrPermission) || text != "" || strings.Contains(err.Error(), root) {
			t.Fatal(text, err)
		}
	}
	if r, err := g.BeginFileSearch(ctx, sibling, localfs.FileQuery{Pattern: "*.txt"}); !errors.Is(err, fs.ErrPermission) || r.ID != "" {
		t.Fatal(r, err)
	}
	if r, err := g.BeginTextSearch(ctx, "content://fixture", localfs.TextQuery{Pattern: "word"}); !errors.Is(err, errors.ErrUnsupported) || r.ID != "" {
		t.Fatal(r, err)
	}
	if _, err := g.WriteFile(ctx, "local.txt", "changed", new("rewrite")); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := g.EditBlock(ctx, "local.txt", "sample", "changed", nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if r, err := g.BeginFileSearch(cancelled, ".", localfs.FileQuery{Pattern: "*.txt"}); !errors.Is(err, context.Canceled) || r.ID != "" {
		t.Fatal(r, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "local.txt")); err != nil || string(got) != "sample" {
		t.Fatal(got, err)
	}
}
