package dcgrant

import (
	"context"
	"errors"
	"io/fs"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/ripgrep"
)

// SearchRow holds one file, matching line or context line. File is root-relative.
type SearchRow struct {
	Type, File, Match string
	Line              int
	Context           bool
}

// SearchPage is a point-in-time view of the incrementally retained rows.
type SearchPage struct {
	Rows                                      []SearchRow
	TotalMatches, TotalResults, ReturnedCount int
	IsComplete, HasMoreResults                bool
	MaxResults                                int
	TimeoutMS                                 int
	Outcome                                   string
	SkippedLines, SkippedFileCount            int
	SkippedFiles                              []string
}

// SearchRun reports completion without granting access to rows or cancellation.
// Copies share the completion signal, not the snapshot or grant.
type SearchRun struct {
	ID   string
	scan *runningSearch
}

// Wait returns nil after publication, context.Canceled on stop or caller
// cancellation, context.DeadlineExceeded on timeout, fs.ErrClosed on grant
// shutdown, or the local scan error. The first cancellation reason wins.
func (r SearchRun) Wait() error {
	if r.scan == nil {
		return fs.ErrInvalid
	}
	<-r.scan.done
	return r.scan.err
}

type runningSearch struct {
	cancel         context.CancelCauseFunc // guarded by searchStore.mu, cleared on completion
	done           chan struct{}
	err            error // written once before closing done
	first          chan struct{}
	snapshot       *searchSnapshot
	timeout, early *time.Timer
}

type searchSnapshot struct {
	rows                           *searchRows
	matches, maxResults, timeoutMS int
	outcome                        string
	skippedLines, skippedFileCount int
	skippedFiles                   []string
	lastSkippedFile                string
	expires                        time.Time
	timer                          *time.Timer
}

// Each prepared grant owns its store. Checking owner also rejects a shallow
// copy of the Grant, which would otherwise share the same map and handles.
type searchStore struct {
	owner     *Grant
	stateDir  string
	directory *searchDirectory
	engine    *ripgrep.Engine
	mu        sync.Mutex
	snapshots map[string]*searchSnapshot
	running   map[string]*runningSearch
	closed    bool
}

// drop and expire run with mu held. Check deadlines on access as well as
// from timers, since a timer callback may be delayed waiting for mu.
func (s *searchStore) drop(id string) error {
	snap := s.snapshots[id]
	if snap == nil {
		return nil
	}
	if snap.timer != nil {
		snap.timer.Stop()
	}
	delete(s.snapshots, id)
	return snap.rows.close()
}

func (s *searchStore) touch(id string, snap *searchSnapshot) {
	snap.expires = time.Now().Add(searchRetention)
	if snap.timer != nil {
		snap.timer.Stop()
	}
	snap.timer = time.AfterFunc(searchRetention, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.expire()
	})
}

func (s *searchStore) expire() {
	now := time.Now()
	for id, snapshot := range s.snapshots {
		if snapshot.outcome != "" && !now.Before(snapshot.expires) {
			s.drop(id)
		}
	}
}

func (s *searchStore) close() error {
	s.mu.Lock()
	s.closed = true
	// Signal every scan first. Each needs mu to finish and free its slot.
	wait := make([]<-chan struct{}, 0, len(s.running))
	for _, scan := range s.running {
		scan.cancel(fs.ErrClosed)
		wait = append(wait, scan.done)
	}
	s.mu.Unlock()
	for _, done := range wait {
		<-done
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	for id := range s.snapshots {
		err = errors.Join(err, s.drop(id))
	}
	if s.directory != nil {
		err = errors.Join(err, s.directory.close())
		s.directory = nil
	}
	return err
}

// AwaitInitial waits no longer than the upstream 40ms first-result window.
func (r SearchRun) AwaitInitial(ctx context.Context) error {
	timer := time.NewTimer(40 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-r.scan.first:
	case <-r.scan.done:
	case <-timer.C:
	case <-ctx.Done():
	}
	return ctx.Err()
}
