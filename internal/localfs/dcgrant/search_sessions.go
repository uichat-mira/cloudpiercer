//go:build linux || darwin || windows

// Local subset of Desktop Commander v0.3.5 src/search-manager.ts
// (startSearch, readSearchResults, terminateSearch, finishSource), d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package dcgrant

import (
	"context"
	"crypto/rand"
	"io/fs"
	"slices"
	"strings"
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

// StartFileSearch and StartTextSearch retain the synchronous snapshot API.
func (g *Grant) StartFileSearch(ctx context.Context, dir string, query localfs.FileQuery) (string, error) {
	return waitForSnapshot(g.BeginFileSearch(ctx, dir, query))
}

func (g *Grant) StartTextSearch(ctx context.Context, dir string, query localfs.TextQuery) (string, error) {
	return waitForSnapshot(g.BeginTextSearch(ctx, dir, query))
}

func waitForSnapshot(run SearchRun, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if err := run.Wait(); err != nil {
		return "", err
	}
	return run.ID, nil
}

// BeginFileSearch returns a live session ID. The caller's context remains
// attached until the scan finishes, subject to the shorter local deadline.
func (g *Grant) BeginFileSearch(ctx context.Context, dir string, query localfs.FileQuery) (SearchRun, error) {
	return g.beginSearch(ctx, dir, query, nil)
}

// BeginTextSearch has the same lifetime and grant requirements as BeginFileSearch.
func (g *Grant) BeginTextSearch(ctx context.Context, dir string, query localfs.TextQuery) (SearchRun, error) {
	return g.beginSearch(ctx, dir, localfs.FileQuery{}, &query)
}

func (g *Grant) beginSearch(ctx context.Context, dir string, fileQuery localfs.FileQuery, query *localfs.TextQuery) (SearchRun, error) {
	work, err := g.prepareSearch(ctx, dir, fileQuery, query)
	if err != nil {
		return SearchRun{}, err
	}
	go work.run()
	return work.handle, nil
}

type searchWork struct {
	store     *searchStore
	files     *localfs.Roots
	handle    SearchRun
	ctx       context.Context
	dir       string
	fileQuery localfs.FileQuery
	query     *localfs.TextQuery
}

func (g *Grant) prepareSearch(ctx context.Context, dir string, fileQuery localfs.FileQuery, query *localfs.TextQuery) (*searchWork, error) {
	s, err := g.lockSearches(ctx, "start_search")
	if err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	if len(s.snapshots)+len(s.running) >= maxSearchSessions {
		return nil, localfs.ErrSearchLimit
	}
	// All checks here are in memory. No unvalidated request gets an ID.
	if len(dir) > 4096 {
		return nil, fs.ErrInvalid
	}
	if err := g.authorize(ctx, "start_search", dir); err != nil {
		return nil, err
	}
	if query == nil {
		if err := g.Files.CheckFileSearch(dir, fileQuery); err != nil {
			return nil, localError(err)
		}
	} else {
		if err := g.Files.CheckTextSearch(dir, *query); err != nil {
			return nil, localError(err)
		}
		// Do not retain caller-owned pointers or large backing strings.
		q := *query
		if q.ContextLines != nil {
			q.ContextLines = new(*q.ContextLines)
		}
		q.Pattern = strings.Clone(q.Pattern)
		q.FilePattern = strings.Clone(q.FilePattern)
		query = &q
	}

	id := "search_" + rand.Text()
	// Keep the first stop reason even if shutdown arrives before the worker
	// has finished unwinding. Release the deadline on every exit path.
	ctx, release := context.WithTimeout(ctx, searchScanTimeout)
	ctx, signal := context.WithCancelCause(ctx)
	scan := &runningSearch{
		cancel: func(reason error) {
			signal(reason)
			release()
		},
		done: make(chan struct{}),
	}
	s.running[id] = scan
	return &searchWork{
		store: s, files: g.Files, handle: SearchRun{ID: id, scan: scan}, ctx: ctx,
		dir: strings.Clone(dir), fileQuery: localfs.FileQuery{Pattern: strings.Clone(fileQuery.Pattern), FilePattern: strings.Clone(fileQuery.FilePattern), IncludeHidden: fileQuery.IncludeHidden, CaseSensitive: fileQuery.CaseSensitive, Literal: fileQuery.Literal}, query: query,
	}, nil
}

func (w *searchWork) run() {
	w.finish(w.scanSnapshot())
}

func (w *searchWork) finish(snapshot *searchSnapshot, err error) {
	s, id, scan := w.store, w.handle.ID, w.handle.scan
	// Stop and Close signal under the same lock. Either completion published
	// first, or we discard the whole result before releasing the slot.
	s.mu.Lock()
	defer s.mu.Unlock()
	if canceled := w.ctx.Err(); canceled != nil {
		// Never forward an arbitrary caller-supplied cause to the reader.
		err = canceled
		if s.closed && context.Cause(w.ctx) == fs.ErrClosed {
			err = fs.ErrClosed
		}
	}
	scan.cancel(nil)
	scan.cancel = nil
	delete(s.running, id)
	if err == nil {
		snapshot.expires = time.Now().Add(searchRetention)
		s.snapshots[id] = snapshot
		snapshot.timer = time.AfterFunc(searchRetention, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.expire()
		})
	}
	scan.err = localError(err)
	close(scan.done)
}

func (w *searchWork) scanSnapshot() (*searchSnapshot, error) {
	var snap searchSnapshot
	if w.query == nil {
		files, err := w.files.SearchFileNames(w.ctx, w.dir, w.fileQuery)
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
		result, err := w.files.SearchText(w.ctx, w.dir, *w.query)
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
	if snap == nil && s.running[id] == nil {
		return SearchPage{}, fs.ErrNotExist
	}
	count := 100
	if length != nil {
		count = *length
	}
	if count < 1 {
		return SearchPage{}, fs.ErrInvalid
	}
	if snap == nil {
		// A running scan can still add rows. DC tail reads never advertise
		// another page, even while more results may arrive.
		return SearchPage{HasMoreResults: offset >= 0}, nil
	}
	total := len(snap.rows)
	start, end := min(offset, total), total
	if offset < 0 {
		start = max(0, total+offset)
	} else {
		end = start + min(count, total-start)
	}
	return SearchPage{
		IsComplete: true, Rows: slices.Clone(snap.rows[start:end]), TotalMatches: snap.matches,
		TotalResults: total, ReturnedCount: end - start, HasMoreResults: end < total,
	}, nil
}

// ListSearches returns only this grant's running and retained IDs.
func (g *Grant) ListSearches(ctx context.Context) ([]string, error) {
	s, err := g.lockSearches(ctx, "list_searches")
	if err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.snapshots)+len(s.running))
	for id := range s.running {
		ids = append(ids, id)
	}
	for id := range s.snapshots {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

// StopSearch removes a completed snapshot or cancels and joins the scan.
// If the stop caller times out, cancellation still runs to completion.
func (g *Grant) StopSearch(ctx context.Context, id string) error {
	s, err := g.lockSearches(ctx, "stop_search")
	if err != nil {
		return err
	}
	if scan := s.running[id]; scan != nil {
		scan.cancel(context.Canceled)
		s.mu.Unlock()
		select {
		case <-scan.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	defer s.mu.Unlock()
	if s.snapshots[id] == nil {
		return fs.ErrNotExist
	}
	s.drop(id)
	return nil
}
