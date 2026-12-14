//go:build linux || darwin || windows

package dcgrant_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

func TestSearchTextOracle(t *testing.T) {
	g, root := directoryGrant(t, "start_search")
	d := searchOracle(t, root)
	wantCases := map[string]bool{"content-default": true, "content-hidden": true, "content-glob": true,
		"content-no-match": true, "content-context": true}
	order := func(a, b localfs.TextRow) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line))
	}
	for {
		var row struct {
			Name string
			Args struct {
				SearchType string
				localfs.TextQuery
			}
			Rows []localfs.TextRow
			Page struct {
				StructuredContent struct{ TotalMatches, TotalResults, ReturnedCount int }
			}
		}
		if err := d.Decode(&row); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if !wantCases[row.Name] {
			continue
		}
		delete(wantCases, row.Name)
		t.Run(row.Name, func(t *testing.T) {
			if row.Args.SearchType != "content" {
				t.Fatal(row.Args)
			}
			got, err := g.SearchText(t.Context(), root, row.Args.TextQuery)
			if err != nil {
				t.Fatal(err)
			}
			for i := range row.Rows {
				row.Rows[i].File = strings.TrimPrefix(row.Rows[i].File, "<ROOT>/")
			}
			slices.SortFunc(row.Rows, order)
			slices.SortFunc(got.Rows, order)
			counts := row.Page.StructuredContent
			if !slices.Equal(got.Rows, row.Rows) || got.TotalMatches != counts.TotalMatches ||
				len(got.Rows) != counts.TotalResults || len(got.Rows) != counts.ReturnedCount {
				t.Fatalf("Go %+v, DC %+v %+v", got, row.Rows, counts)
			}
			t.Logf("matches=%d rows=%d %+v", got.TotalMatches, len(got.Rows), got.Rows)
		})
	}
	if len(wantCases) != 0 {
		t.Fatalf("missing DC evidence: %v", wantCases)
	}
}

func TestSearchTextOverlap(t *testing.T) {
	g, root := directoryGrant(t, "start_search")
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "outside\n first \r\nHi hi\r\nmiddle\nhi\nHI\nlast\noutside")
	write("b.txt", "different file")
	write("skip.md", "hi")
	searchLink(t, "a.txt", filepath.Join(root, "alias.txt"))
	one := 1
	got, err := g.SearchText(t.Context(), ".", localfs.TextQuery{Pattern: "hi", ContextLines: &one, FilePattern: "*.txt"})
	want := []localfs.TextRow{
		{File: "a.txt", Line: 2, Match: "first", Context: true},
		{File: "a.txt", Line: 3, Match: "Hi"},
		{File: "a.txt", Line: 4, Match: "middle", Context: true},
		{File: "a.txt", Line: 5, Match: "hi"},
		{File: "a.txt", Line: 6, Match: "HI"},
		{File: "a.txt", Line: 7, Match: "last", Context: true},
	}
	if err != nil || got.TotalMatches != 3 || !slices.Equal(got.Rows, want) {
		t.Fatalf("overlap: %+v %v", got, err)
	}
}

func TestSearchTextDefaultWindow(t *testing.T) {
	g, root := directoryGrant(t, "start_search")
	content := strings.Repeat("before\n", 6) + "穿云\n" + strings.Repeat("界", 102) + "\n" + strings.Repeat("after\n", 5)
	if err := os.WriteFile(filepath.Join(root, "text.txt"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := g.SearchText(t.Context(), ".", localfs.TextQuery{Pattern: "穿云"})
	if err != nil || got.TotalMatches != 1 || len(got.Rows) != 11 || got.Rows[0].Line != 2 ||
		got.Rows[5].Context || got.Rows[5].Match != "穿云" || got.Rows[6].Match != strings.Repeat("界", 101) || got.Rows[10].Line != 12 {
		t.Fatalf("default window: %+v %v", got, err)
	}
}

func TestSearchTextBoundaries(t *testing.T) {
	read, _ := directoryGrant(t, "read_file")
	q := localfs.TextQuery{Pattern: "needle"}
	if _, err := read.SearchText(t.Context(), ".", q); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("missing start_search: %v", err)
	}
	g, root := directoryGrant(t, "start_search")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := g.SearchText(ctx, ".", q); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	large := 6
	for _, tc := range []struct {
		dir   string
		query localfs.TextQuery
		want  error
	}{
		{filepath.Dir(root), q, fs.ErrPermission},
		{"subdir", q, errors.ErrUnsupported},
		{".", localfs.TextQuery{}, fs.ErrInvalid},
		{".", localfs.TextQuery{Pattern: strings.Repeat("a", 257)}, fs.ErrInvalid},
		{".", localfs.TextQuery{Pattern: "needle", ContextLines: &large}, fs.ErrInvalid},
		{".", localfs.TextQuery{Pattern: "needle", FilePattern: "*.md"}, errors.ErrUnsupported},
		{".", localfs.TextQuery{Pattern: "n.*"}, errors.ErrUnsupported},
	} {
		got, err := g.SearchText(t.Context(), tc.dir, tc.query)
		if !errors.Is(err, tc.want) || got.Rows != nil || got.TotalMatches != 0 {
			t.Errorf("%+v: %+v %v", tc, got, err)
		}
	}
}

func TestSearchTextLimits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		files   int
		content string
		want    error
	}{
		{"nul", 1, "a\x00b", errors.ErrUnsupported},
		{"non-UTF8", 1, "\xff", errors.ErrUnsupported},
		{"line", 1, strings.Repeat("a", (16<<10)+1), localfs.ErrSearchLimit},
		{"file", 1, strings.Repeat("a", (1<<20)+1), localfs.ErrFileLimit},
		{"bytes across files", 4, strings.Repeat(strings.Repeat("a", 1023)+"\n", 1024), localfs.ErrFileLimit},
		{"file count", 256, "", localfs.ErrSearchLimit},
		{"rows", 1, strings.Repeat("hit\n", 1024), localfs.ErrSearchLimit},
		{"output bytes", 1, strings.Repeat("hit\n"+strings.Repeat("b", 120)+"\n", 510), localfs.ErrSearchLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, root := directoryGrant(t, "start_search")
			if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hit"), 0600); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < tc.files; i++ {
				name := fmt.Sprintf("b%d.txt", i)
				if tc.name == "output bytes" {
					name = strings.Repeat("b", 215) + ".txt"
				}
				if err := os.WriteFile(filepath.Join(root, name), []byte(tc.content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := g.SearchText(t.Context(), ".", localfs.TextQuery{Pattern: "hit"})
			if !errors.Is(err, tc.want) || got.Rows != nil || got.TotalMatches != 0 {
				t.Fatalf("got %d rows, %d hits, %v; want no partial results and %v", len(got.Rows), got.TotalMatches, err, tc.want)
			}
		})
	}
}
