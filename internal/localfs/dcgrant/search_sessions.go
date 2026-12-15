//go:build linux || darwin || windows

// Local subset of Desktop Commander v0.3.5 src/search-manager.ts
// (startSearch, readSearchResults, terminateSearch, finishSource), d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package dcgrant

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"github.com/uichat-mira/cloudpiercer/internal/ripgrep"
)

const (
	maxSearchSessions = 8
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

// SearchOptions separates the lifetime of a published MCP search from the
// initial call. Direct callers keep the caller's cancellation by default.
type SearchOptions struct {
	Detached         bool
	TimeoutMS        *int
	EarlyTermination *bool
}

func (g *Grant) BeginFileSearch(ctx context.Context, dir string, query localfs.FileQuery, opts ...SearchOptions) (SearchRun, error) {
	return g.beginSearch(ctx, dir, query, nil, opts...)
}
func (g *Grant) BeginTextSearch(ctx context.Context, dir string, query localfs.TextQuery, opts ...SearchOptions) (SearchRun, error) {
	return g.beginSearch(ctx, dir, localfs.FileQuery{}, &query, opts...)
}
func (g *Grant) beginSearch(ctx context.Context, dir string, fileQuery localfs.FileQuery, query *localfs.TextQuery, opts ...SearchOptions) (SearchRun, error) {
	work, err := g.prepareSearch(ctx, dir, fileQuery, query, opts...)
	if err != nil {
		return SearchRun{}, err
	}
	go work.run()
	return work.handle, nil
}

type searchWork struct {
	store     *searchStore
	files     *localfs.Roots
	engine    *ripgrep.Engine
	handle    SearchRun
	ctx       context.Context
	dir       string
	fileQuery localfs.FileQuery
	query     *localfs.TextQuery
	early     bool
	signal    context.CancelCauseFunc
}

func (g *Grant) prepareSearch(ctx context.Context, dir string, fileQuery localfs.FileQuery, query *localfs.TextQuery, opts ...SearchOptions) (*searchWork, error) {
	s, err := g.lockSearches(ctx, "start_search")
	if err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	if len(s.running) >= maxSearchSessions {
		return nil, localfs.ErrSearchLimit
	}
	// No unvalidated request gets an ID.
	if err := g.authorize(ctx, "start_search", dir); err != nil {
		return nil, err
	}
	if query == nil {
		if err := g.Files.CheckFileSearch(dir, fileQuery); err != nil {
			return nil, localError(err)
		}
	} else {
		if err := s.openEngine(ctx); err != nil {
			return nil, localError(err)
		}
		if err := g.Files.CheckTextSearch(ctx, s.engine, dir, *query); err != nil {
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

	var opt SearchOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	timeout := 0
	exact := query == nil && fileQuery.ExactFilename()
	if exact {
		timeout = 1500
	}
	if opt.TimeoutMS != nil {
		timeout = *opt.TimeoutMS
	}
	if timeout < 0 {
		return nil, fs.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.directory == nil {
		s.directory, err = openSearchDirectory(ctx, s.stateDir)
		if err != nil {
			return nil, localError(err)
		}
	}
	rows, err := newSearchRows(s.directory.path)
	if err != nil {
		return nil, localError(err)
	}
	id := "search_" + rand.Text()
	if opt.Detached {
		ctx = context.WithoutCancel(ctx)
	}
	ctx, signal := context.WithCancelCause(ctx)
	snap := &searchSnapshot{rows: rows, timeoutMS: timeout, maxResults: fileQuery.MaxResults}
	if query != nil {
		snap.maxResults = query.MaxResults
	}
	scan := &runningSearch{cancel: signal, done: make(chan struct{}), first: make(chan struct{}), snapshot: snap}
	if timeout > 0 {
		ms := min(int64(timeout), int64(math.MaxInt64/int64(time.Millisecond)))
		scan.timeout = time.AfterFunc(time.Duration(ms)*time.Millisecond, func() { signal(context.DeadlineExceeded) })
	}
	s.running[id] = scan
	s.snapshots[id] = snap
	return &searchWork{
		store: s, files: g.Files, engine: s.engine, handle: SearchRun{ID: id, scan: scan}, ctx: ctx,
		dir: strings.Clone(dir), fileQuery: localfs.FileQuery{Pattern: strings.Clone(fileQuery.Pattern), FilePattern: strings.Clone(fileQuery.FilePattern), IncludeHidden: fileQuery.IncludeHidden, CaseSensitive: fileQuery.CaseSensitive, Literal: fileQuery.Literal, MaxResults: fileQuery.MaxResults}, query: query,
		signal: signal, early: exact && (opt.EarlyTermination == nil || *opt.EarlyTermination),
	}, nil
}

var errEarlyFilename = errors.New("exact filename found")

func (w *searchWork) run() { w.finish(w.scanRows()) }

func (w *searchWork) finish(err error) {
	s, id, scan := w.store, w.handle.ID, w.handle.scan
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := scan.snapshot
	err = errors.Join(err, snap.rows.seal())
	cause := context.Cause(w.ctx)
	switch {
	case errors.Is(cause, fs.ErrClosed):
		err = fs.ErrClosed
		snap.outcome = "stopped"
	case errors.Is(cause, context.DeadlineExceeded):
		err = context.DeadlineExceeded
		snap.outcome = "timed_out"
	case errors.Is(cause, errEarlyFilename):
		err = nil
		snap.outcome = "completed"
	case w.ctx.Err() != nil:
		err = context.Canceled
		snap.outcome = "stopped"
	case err != nil:
		if snap.matches > 0 {
			snap.outcome = "partial"
		} else {
			snap.outcome = "failed"
		}
	case snap.maxResults > 0 && snap.matches >= snap.maxResults:
		snap.outcome = "max_results"
	default:
		snap.outcome = "completed"
	}
	if scan.timeout != nil {
		scan.timeout.Stop()
	}
	if scan.early != nil {
		scan.early.Stop()
	}
	scan.cancel(nil)
	scan.cancel = nil
	delete(s.running, id)
	if !s.closed {
		s.touch(id, snap)
	}
	scan.err = localError(err)
	close(scan.done)
}

func (w *searchWork) scanRows() error {
	emit := func(row SearchRow) error {
		s, scan := w.store, w.handle.scan
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := w.ctx.Err(); err != nil {
			return err
		}
		snap := scan.snapshot
		if err := snap.rows.append(row); err != nil {
			return err
		}
		if snap.rows.count == 1 {
			close(scan.first)
		}
		if !row.Context {
			snap.matches++
		}
		if w.early && scan.early == nil {
			// DC allows another 100ms of results after an exact filename hit.
			scan.early = time.AfterFunc(100*time.Millisecond, func() { w.signal(errEarlyFilename) })
		}
		return nil
	}
	if w.query == nil {
		return w.files.VisitFileNames(w.ctx, w.dir, w.fileQuery, func(file string) error { return emit(SearchRow{Type: "file", File: file}) })
	}
	return w.files.VisitText(w.ctx, w.engine, w.dir, *w.query, func(row localfs.TextRow) error {
		return emit(SearchRow{Type: "content", File: row.File, Line: row.Line, Match: row.Match, Context: row.Context})
	}, func(file string) {
		w.store.mu.Lock()
		defer w.store.mu.Unlock()
		snap := w.handle.scan.snapshot
		snap.skippedLines++
		if snap.lastSkippedFile != file {
			snap.skippedFileCount++
			snap.lastSkippedFile = file
			if len(snap.skippedFiles) < 5 {
				snap.skippedFiles = append(snap.skippedFiles, file)
			}
		}
	})
}

// GetMoreSearchResults reads a stable prefix of the live disk log.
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
	total := snap.rows.count
	start, end := min(offset, total), total
	if offset < 0 {
		start = max(0, total+offset)
	} else {
		end = start + min(count, total-start)
	}
	rows, err := snap.rows.page(start, end)
	if err != nil {
		return SearchPage{}, localError(err)
	}
	complete := snap.outcome != ""
	if complete {
		s.touch(id, snap)
	}
	return SearchPage{Rows: rows, IsComplete: complete, Outcome: snap.outcome, TimeoutMS: snap.timeoutMS,
		SkippedLines: snap.skippedLines, SkippedFileCount: snap.skippedFileCount, SkippedFiles: slices.Clone(snap.skippedFiles),
		MaxResults: snap.maxResults, TotalMatches: snap.matches, TotalResults: total, ReturnedCount: end - start,
		HasMoreResults: offset >= 0 && (end < total || !complete)}, nil
}

// ListSearches returns only this grant's running and retained IDs.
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

// StopSearch retains completed results and cancels and joins a live scan.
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
	return nil
}

// DiscardUnpublishedSearch is only used by the host when a canceled start
// response never delivered the handle. It is not an MCP tool.
func (g *Grant) DiscardUnpublishedSearch(ctx context.Context, id string) error {
	if err := g.StopSearch(ctx, id); err != nil {
		return err
	}
	s, err := g.lockSearches(ctx, "stop_search")
	if err != nil {
		return err
	}
	defer s.mu.Unlock()
	return s.drop(id)
}
