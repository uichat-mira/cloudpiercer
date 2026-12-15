//go:build linux || darwin || windows

package dcgrant_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

var searchTools = []string{"start_search", "get_more_search_results", "list_searches", "stop_search"}

func TestSearchSessionOracle(t *testing.T) {
	g, root := directoryGrant(t, searchTools...)
	d := searchOracle(t, root)
	type answer struct {
		StructuredContent struct {
			TotalMatches, TotalResults, ReturnedCount int
			HasMoreResults, IsComplete                bool
			Outcome                                   string
		}
	}
	remaining := []string{"file-glob", "content-default", "content-hidden", "content-glob", "content-no-match", "content-context"}
	order := func(a, b dcgrant.SearchRow) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line))
	}
	for {
		var row struct {
			Name string
			Args struct {
				SearchType string
				localfs.TextQuery
			}
			Rows                     []dcgrant.SearchRow
			Page, First, Next, Empty answer
		}
		if err := d.Decode(&row); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if row.Name == "empty-pattern-observation" {
			continue
		}
		i := slices.Index(remaining, row.Name)
		if i < 0 {
			t.Fatalf("unexpected case %q", row.Name)
		}
		remaining = slices.Delete(remaining, i, i+1)
		t.Run(row.Name, func(t *testing.T) {
			ctx := t.Context()
			var id string
			var err error
			switch row.Args.SearchType {
			case "files":
				id, err = g.StartFileSearch(ctx, root, localfs.FileQuery{Pattern: row.Args.Pattern})
			case "content":
				id, err = g.StartTextSearch(ctx, root, row.Args.TextQuery)
			default:
				t.Fatal(row.Args.SearchType)
			}
			if id == "" || err != nil {
				t.Fatalf("start: %q %v", id, err)
			}
			read := func(offset, length int, want answer) []dcgrant.SearchRow {
				t.Helper()
				page, err := g.GetMoreSearchResults(ctx, id, offset, &length)
				w := want.StructuredContent
				if err != nil || !page.IsComplete || !w.IsComplete || w.Outcome != "completed" ||
					page.TotalMatches != w.TotalMatches || page.TotalResults != w.TotalResults ||
					page.ReturnedCount != w.ReturnedCount || len(page.Rows) != w.ReturnedCount ||
					page.HasMoreResults != w.HasMoreResults {
					t.Fatalf("offset %d length %d: %+v %v, DC %+v", offset, length, page, err, w)
				}
				return page.Rows
			}
			// Same offsets as local-oracle.mjs. DC's parallel file order can
			// differ, so compare page positions against this snapshot.
			all := read(0, 20, row.Page)
			first := read(0, 1, row.First)
			next := read(1, 1, row.Next)
			read(20, 2, row.Empty)
			if !slices.Equal(first, all[:min(1, len(all))]) || !slices.Equal(next, all[min(1, len(all)):min(2, len(all))]) {
				t.Fatalf("unstable pages %v / %v vs %v", first, next, all)
			}
			for i := range row.Rows {
				row.Rows[i].File = strings.TrimPrefix(row.Rows[i].File, "<ROOT>/")
			}
			slices.SortFunc(all, order)
			slices.SortFunc(row.Rows, order)
			if !slices.Equal(all, row.Rows) {
				t.Fatalf("Go %+v, DC %+v", all, row.Rows)
			}
			if err := g.StopSearch(ctx, id); err != nil {
				t.Fatal(err)
			}
		})
	}
	if len(remaining) != 0 {
		t.Fatalf("missing DC cases: %v", remaining)
	}
}

func TestSearchSessionOwnership(t *testing.T) {
	ctx := t.Context()
	f := newGrantFixture(t)
	root := filepath.Join(f.base, "workspace")
	f.cfg.Tools = searchTools
	owner, err := f.prepare(t, root)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	other, err := f.prepare(t, root)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	id, err := owner.StartFileSearch(ctx, ".", localfs.FileQuery{Pattern: "*.txt"})
	if err != nil {
		t.Fatal(err)
	}
	otherID, err := other.StartFileSearch(ctx, ".", localfs.FileQuery{Pattern: "*.txt"})
	if err != nil || id == otherID {
		t.Fatalf("second grant: %q, %v", otherID, err)
	}
	if ids, err := other.ListSearches(ctx); err != nil || !slices.Equal(ids, []string{otherID}) {
		t.Fatalf("foreign list %q %v", ids, err)
	}
	if _, err := other.GetMoreSearchResults(ctx, id, 0, nil); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := other.StopSearch(ctx, id); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	copied := *owner
	if _, err := copied.ListSearches(ctx); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := copied.GetMoreSearchResults(ctx, id, 0, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if err := copied.StopSearch(ctx, id); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if ids, err := owner.ListSearches(ctx); err != nil || !slices.Equal(ids, []string{id}) {
		t.Fatalf("owner list %q %v", ids, err)
	}
	if err := owner.StopSearch(ctx, id); err != nil {
		t.Fatal(err)
	}
	if p, err := owner.GetMoreSearchResults(ctx, id, 0, nil); err != nil || !p.IsComplete || p.Outcome != "completed" {
		t.Fatal(p, err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := other.GetMoreSearchResults(ctx, otherID, 0, nil); !errors.Is(err, fs.ErrClosed) {
		t.Fatal(err)
	}
	if _, err := other.ListSearches(ctx); !errors.Is(err, fs.ErrClosed) {
		t.Fatal(err)
	}
	if _, err := other.StartFileSearch(ctx, ".", localfs.FileQuery{Pattern: "*.txt"}); !errors.Is(err, fs.ErrClosed) {
		t.Fatal(err)
	}
}

func TestSearchSessionPermissions(t *testing.T) {
	ctx := t.Context()
	g, root := directoryGrant(t, "start_search")
	id, err := g.StartFileSearch(ctx, root, localfs.FileQuery{Pattern: "*.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.GetMoreSearchResults(ctx, id, 0, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := g.ListSearches(ctx); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if err := g.StopSearch(ctx, id); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	read, _ := directoryGrant(t, "read_file")
	if _, err := read.StartTextSearch(ctx, ".", localfs.TextQuery{Pattern: "abc"}); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := g.StartFileSearch(ctx, filepath.Dir(root), localfs.FileQuery{Pattern: "*.txt"}); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
}

func TestSearchSessionStablePage(t *testing.T) {
	g, root := directoryGrant(t, searchTools...)
	ctx := t.Context()
	file := filepath.Join(root, "f.txt")
	if err := os.WriteFile(file, []byte(strings.Repeat("hit\n", 101)), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := g.StartTextSearch(ctx, ".", localfs.TextQuery{Pattern: "hit"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	page, err := g.GetMoreSearchResults(ctx, id, 0, nil)
	if err != nil || page.ReturnedCount != 100 || !page.HasMoreResults || page.TotalMatches != 101 {
		t.Fatalf("%+v %v", page, err)
	}
	page.Rows[0].Match = "changed"
	for _, tc := range []struct {
		offset, length, first, count int
		more                         bool
	}{
		{0, 1, 1, 1, true}, {-2, 1, 100, 2, false}, {math.MinInt, 1, 1, 101, false},
		{100, math.MaxInt, 101, 1, false}, {101, 1, 0, 0, false}, {math.MaxInt, 1, 0, 0, false},
	} {
		p, err := g.GetMoreSearchResults(ctx, id, tc.offset, &tc.length)
		if err != nil || p.ReturnedCount != tc.count || p.HasMoreResults != tc.more || len(p.Rows) != tc.count ||
			tc.count > 0 && (p.Rows[0].Line != tc.first || p.Rows[0].Match != "hit") {
			t.Errorf("%+v: %+v %v", tc, p, err)
		}
	}
	zero := 0
	if _, err := g.GetMoreSearchResults(ctx, id, 0, &zero); !errors.Is(err, fs.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSearchSessionExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, root := directoryGrant(t, searchTools...)
		ctx := t.Context()
		id, err := g.StartFileSearch(ctx, ".", localfs.FileQuery{Pattern: "*.txt"})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Minute)
		if _, err := g.GetMoreSearchResults(ctx, id, 0, nil); err != nil {
			t.Fatal(err)
		}
		newer, err := g.StartFileSearch(ctx, ".", localfs.FileQuery{Pattern: "*.txt"})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if ids, err := g.ListSearches(ctx); err != nil || len(ids) != 2 || !slices.Contains(ids, id) || !slices.Contains(ids, newer) {
			t.Fatal(ids, err)
		}
		time.Sleep(4 * time.Minute)
		synctest.Wait()
		checkGone(t, g, id)
		checkGone(t, g, newer)
		entries, err := os.ReadDir(filepath.Join(filepath.Dir(root), "state"))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "search-") {
				t.Fatal("expired search left disk files", entry.Name())
			}
		}
	})
}

func TestSearchSessionCapacity(t *testing.T) {
	g, _ := directoryGrant(t, searchTools...)
	ctx := t.Context()
	expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	if id, err := g.StartFileSearch(expired, ".", localfs.FileQuery{Pattern: "*.txt"}); id != "" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%q %v", id, err)
	}
	if id, err := g.StartTextSearch(ctx, ".", localfs.TextQuery{}); id != "" || !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("%q %v", id, err)
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			id, err := g.StartFileSearch(ctx, ".", localfs.FileQuery{Pattern: "*.txt"})
			if errors.Is(err, localfs.ErrSearchLimit) && id == "" {
				return
			}
			if err != nil || id == "" {
				t.Errorf("%q %v", id, err)
				return
			}
			if _, err := g.GetMoreSearchResults(ctx, id, 0, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	ids, err := g.ListSearches(ctx)
	if err != nil || len(ids) < 8 || len(ids) > 16 {
		t.Fatalf("%q %v", ids, err)
	}
	if err := g.StopSearch(ctx, ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := g.StartFileSearch(ctx, ".", localfs.FileQuery{Pattern: "*.txt"}); err != nil {
		t.Fatal(err)
	}
}

func TestSearchSessionRetentionBeyondOldLimits(t *testing.T) {
	g, root := directoryGrant(t, searchTools...)
	for _, tc := range []struct {
		suffix       string
		count, width int
	}{
		{"rows", 1025, 0}, {"bytes", 1024, 240},
	} {
		dir := filepath.Join(root, "synthetic")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < tc.count; i++ {
			name := fmt.Sprintf("%04d%s%s", i, strings.Repeat("a", tc.width), tc.suffix)
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		id, err := g.StartFileSearch(t.Context(), ".", localfs.FileQuery{Pattern: "*" + tc.suffix})
		if err != nil {
			t.Fatal(tc.suffix, err)
		}
		seen := map[string]bool{}
		for offset := 0; offset < tc.count; offset += 100 {
			page, err := g.GetMoreSearchResults(t.Context(), id, offset, new(100))
			if err != nil || !page.IsComplete || page.TotalResults != tc.count || page.TotalMatches != tc.count || page.ReturnedCount != min(100, tc.count-offset) || page.HasMoreResults != (offset+100 < tc.count) {
				t.Fatal(tc.suffix, offset, page, err)
			}
			for _, row := range page.Rows {
				if seen[row.File] || !strings.HasSuffix(row.File, tc.suffix) {
					t.Fatal(row)
				}
				seen[row.File] = true
			}
		}
		if len(seen) != tc.count {
			t.Fatal(len(seen))
		}
	}
	if ids, err := g.ListSearches(t.Context()); err != nil || len(ids) != 2 {
		t.Fatal(ids, err)
	}
}
