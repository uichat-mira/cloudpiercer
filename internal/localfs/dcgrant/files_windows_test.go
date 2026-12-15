package dcgrant_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"golang.org/x/sys/windows"
)

func TestWindowsGrantPaths(t *testing.T) {
	g, root := directoryGrant(t, "read_file", "write_file", "create_directory", "start_search")
	ctx := t.Context()
	if _, err := g.CreateDirectory(ctx, "mixed/inner"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.WriteFile(ctx, "mixed\\inner/笔记.txt", "sample", nil); err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(root, "mixed", "inner", "笔记.txt")
	for _, p := range []string{abs, filepath.ToSlash(abs), strings.ToLower(abs[:1]) + abs[1:], ".\\mixed/inner\\笔记.txt"} {
		got, err := g.ReadFile(ctx, p, 0, nil)
		if err != nil || !strings.HasSuffix(got, "\n\nsample") {
			t.Fatal(p, got, err)
		}
	}
	for _, p := range []string{filepath.VolumeName(root) + "note.txt", "\\note.txt", "mixed\\inner\\笔记.txt:more", "mixed.\\inner", "CON"} {
		if got, err := g.ReadFile(ctx, p, 0, nil); !errors.Is(err, fs.ErrPermission) || got != "" {
			t.Fatal(p, got, err)
		}
		if r, err := g.BeginFileSearch(ctx, p, localfs.FileQuery{Pattern: "*.txt"}); !errors.Is(err, fs.ErrPermission) || r.ID != "" {
			t.Fatal(p, r, err)
		}
	}
}

func TestWindowsHiddenAttributes(t *testing.T) {
	g, root := directoryGrant(t, "start_search")
	if err := os.Mkdir(filepath.Join(root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"plain.txt", "dim.txt", "folder/nested.txt"} {
		seed(t, root, name, "mark")
	}
	for _, name := range []string{"dim.txt", "folder"} {
		p, err := windows.UTF16PtrFromString(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		a, err := windows.GetFileAttributes(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.SetFileAttributes(p, (a&^windows.FILE_ATTRIBUTE_NORMAL)|windows.FILE_ATTRIBUTE_HIDDEN); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		hidden bool
		filter string
		want   []string
	}{
		{false, "", []string{"plain.txt"}},
		{false, "*.txt", []string{"dim.txt", "plain.txt"}},
		{true, "", []string{"dim.txt", "folder/nested.txt", "plain.txt"}},
	} {
		got, err := g.SearchText(t.Context(), ".", localfs.TextQuery{Pattern: "mark", IncludeHidden: tc.hidden, FilePattern: tc.filter})
		if err != nil || got.TotalMatches != len(tc.want) || len(got.Rows) != len(tc.want) {
			t.Fatal(tc, got, err)
		}
		for i, want := range tc.want {
			if got.Rows[i].File != want {
				t.Fatal(tc, got)
			}
		}
	}
	if got, err := g.SearchFileNames(t.Context(), ".", localfs.FileQuery{Pattern: "*.txt"}); err != nil || !slices.Equal(got, []string{"dim.txt", "plain.txt"}) {
		t.Fatal(got, err)
	}
}

func TestWindowsRefuseLinkedReplacement(t *testing.T) {
	g, root := directoryGrant(t, "edit_block", "write_file")
	seed(t, root, "note.txt", "before")
	a, b := filepath.Join(root, "note.txt"), filepath.Join(root, "second.txt")
	if err := os.Link(a, b); err != nil {
		t.Fatal(err)
	}
	if got, err := g.EditBlock(t.Context(), "note.txt", "before", "after", nil); !errors.Is(err, errors.ErrUnsupported) || got.Replacements != 0 {
		t.Fatal(got, err)
	}
	if got, err := g.WriteFile(t.Context(), "note.txt", "after", new("rewrite")); !errors.Is(err, errors.ErrUnsupported) || got != "" {
		t.Fatal(got, err)
	}
	for _, path := range []string{a, b} {
		if got, err := os.ReadFile(path); err != nil || string(got) != "before" {
			t.Fatal(got, err)
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
}

// A normal NTFS file may explicitly opt in/out of indexing independently
// of its parent. Replacing its bytes must not discard that attribute.
func TestWindowsWritePreservesIndexing(t *testing.T) {
	g, root := directoryGrant(t, "read_file", "write_file")
	for _, tc := range []struct {
		name  string
		attrs uint32
	}{
		{"indexed.txt", windows.FILE_ATTRIBUTE_ARCHIVE},
		{"not-indexed.txt", windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed(t, root, tc.name, "old")
			p, err := windows.UTF16PtrFromString(filepath.Join(root, tc.name))
			if err != nil {
				t.Fatal(err)
			}
			if err := windows.SetFileAttributes(p, tc.attrs); err != nil {
				t.Fatal(err)
			}
			before, err := windows.GetFileAttributes(p)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g.WriteFile(t.Context(), tc.name, "new", new("rewrite")); err != nil {
				t.Fatal(err)
			}
			after, err := windows.GetFileAttributes(p)
			if err != nil {
				t.Fatal(err)
			}
			if before&windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED != after&windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED {
				t.Fatalf("index flag changed %#x -> %#x", before, after)
			}
			if got, err := os.ReadFile(filepath.Join(root, tc.name)); err != nil || string(got) != "new" {
				t.Fatal(string(got), err)
			}
		})
	}
}
