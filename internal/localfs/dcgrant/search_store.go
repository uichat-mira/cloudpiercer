package dcgrant

import (
	"context"
	"io/fs"
	"sync"
	"time"
)

// SearchRow holds one file, matching line or context line. File is root-relative.
type SearchRow struct {
	Type, File, Match string
	Line              int
	Context           bool
}

// SearchPage counts all rows, including context. A running scan has no
// visible rows until it commits its complete snapshot.
type SearchPage struct {
	Rows                                      []SearchRow
	TotalMatches, TotalResults, ReturnedCount int
	IsComplete, HasMoreResults                bool
	MaxResults                                int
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
	cancel context.CancelCauseFunc // guarded by searchStore.mu, cleared on completion
	done   chan struct{}
	err    error // written once before closing done
}

type searchSnapshot struct {
	rows       []SearchRow
	matches    int
	maxResults int
	expires    time.Time
	timer      *time.Timer
}

// Each prepared grant owns its store. Checking owner also rejects a shallow
// copy of the Grant, which would otherwise share the same map and handles.
type searchStore struct {
	owner     *Grant
	mu        sync.Mutex
	snapshots map[string]*searchSnapshot
	running   map[string]*runningSearch
	closed    bool
}

// drop and expire run with mu held. Check deadlines on access as well as
// from timers, since a timer callback may be delayed waiting for mu.
func (s *searchStore) drop(id string) {
	s.snapshots[id].timer.Stop()
	delete(s.snapshots, id)
}

func (s *searchStore) expire() {
	now := time.Now()
	for id, snapshot := range s.snapshots {
		if !now.Before(snapshot.expires) {
			s.drop(id)
		}
	}
}

func (s *searchStore) close() {
	s.mu.Lock()
	s.closed = true
	for id := range s.snapshots {
		s.drop(id)
	}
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
}
