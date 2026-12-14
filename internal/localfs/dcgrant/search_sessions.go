//go:build linux || darwin || windows

// Completed-page subset of Desktop Commander v0.3.5 src/search-manager.ts
// (readSearchResults), d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package dcgrant

import (
	"context"
	"crypto/rand"
	"io/fs"
	"slices"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

const (
	maxSearchSessions = 8
	maxSnapshotRows   = 1024
	maxSnapshotBytes  = 256 << 10
	searchScanTimeout = 5 * time.Second
	searchRetention   = 5 * time.Minute
)

// lockSearches returns the grant's locked store on success.
func (g *Grant) lockSearches(ctx context.Context, tool string) (*searchStore, error) {
	if err := g.checkTool(ctx, tool); err != nil {
		return nil, err
	}
	s := g.searches
	if s == nil || s.owner != g {
		return nil, fs.ErrPermission
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, fs.ErrClosed
	}
	s.expire()
	return s, nil
}

// StartFileSearch and StartTextSearch return an ID only after the scan
// succeeds. No running search is exposed or left behind on failure.
func (g *Grant) StartFileSearch(ctx context.Context, dir, pattern string) (string, error) {
	return g.startSearch(ctx, dir, pattern, nil)
}

func (g *Grant) StartTextSearch(ctx context.Context, dir string, query localfs.TextQuery) (string, error) {
	return g.startSearch(ctx, dir, "", &query)
}

func (g *Grant) startSearch(ctx context.Context, dir, pattern string, query *localfs.TextQuery) (string, error) {
	s, err := g.lockSearches(ctx, "start_search")
	if err != nil {
		return "", err
	}
	// Reserve capacity before scanning, without holding the lock over I/O.
	if len(s.snapshots)+s.starting >= maxSearchSessions {
		s.mu.Unlock()
		return "", localfs.ErrSearchLimit
	}
	s.starting++
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, searchScanTimeout)
	defer cancel()
	snapshot, err := g.scanSnapshot(ctx, dir, pattern, query)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starting--
	if err != nil {
		return "", err
	}
	if s.closed {
		return "", fs.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	id := "search_" + rand.Text()
	snapshot.expires = time.Now().Add(searchRetention)
	s.snapshots[id] = snapshot
	snapshot.timer = time.AfterFunc(searchRetention, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.expire()
	})
	return id, nil
}

func (g *Grant) scanSnapshot(ctx context.Context, dir, pattern string, query *localfs.TextQuery) (*searchSnapshot, error) {
	var snap searchSnapshot
	if query == nil {
		files, err := g.SearchFileNames(ctx, dir, pattern)
		if err != nil {
			return nil, err
		}
		if len(files) > maxSnapshotRows {
			return nil, localfs.ErrSearchLimit
		}
		snap.matches = len(files)
		for _, file := range files {
			snap.rows = append(snap.rows, SearchRow{Type: "file", File: file})
		}
	} else {
		result, err := g.SearchText(ctx, dir, *query)
		if err != nil {
			return nil, err
		}
		if len(result.Rows) > maxSnapshotRows {
			return nil, localfs.ErrSearchLimit
		}
		snap.matches = result.TotalMatches
		for _, row := range result.Rows {
			snap.rows = append(snap.rows, SearchRow{Type: "content", File: row.File,
				Line: row.Line, Match: row.Match, Context: row.Context})
		}
	}
	remaining := maxSnapshotBytes
	for _, row := range snap.rows {
		remaining -= len(row.File) + len(row.Match)
		if remaining < 0 {
			return nil, localfs.ErrSearchLimit
		}
	}
	return &snap, nil
}

// GetMoreSearchResults returns an independent page. Negative offsets select
// the tail regardless of length. Clamp before adding to avoid integer overflow.
func (g *Grant) GetMoreSearchResults(ctx context.Context, id string, offset int, length *int) (SearchPage, error) {
	s, err := g.lockSearches(ctx, "get_more_search_results")
	if err != nil {
		return SearchPage{}, err
	}
	defer s.mu.Unlock()
	snap := s.snapshots[id]
	if snap == nil {
		return SearchPage{}, fs.ErrNotExist
	}
	count := 100
	if length != nil {
		count = *length
	}
	if count < 1 {
		return SearchPage{}, fs.ErrInvalid
	}
	total := len(snap.rows)
	start, end := min(offset, total), total
	if offset < 0 {
		start = max(0, total+offset)
	} else {
		end = start + min(count, total-start)
	}
	return SearchPage{
		Rows: slices.Clone(snap.rows[start:end]), TotalMatches: snap.matches,
		TotalResults: total, ReturnedCount: end - start, HasMoreResults: end < total,
	}, nil
}

// ListSearches returns only this grant's completed, unexpired IDs.
func (g *Grant) ListSearches(ctx context.Context) ([]string, error) {
	s, err := g.lockSearches(ctx, "list_searches")
	if err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.snapshots))
	for id := range s.snapshots {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

// StopSearch releases a completed snapshot. It cannot interrupt a scan.
func (g *Grant) StopSearch(ctx context.Context, id string) error {
	s, err := g.lockSearches(ctx, "stop_search")
	if err != nil {
		return err
	}
	defer s.mu.Unlock()
	if s.snapshots[id] == nil {
		return fs.ErrNotExist
	}
	s.drop(id)
	return nil
}
