package dcgrant

import (
	"sync"
	"time"
)

// SearchRow holds one file, matching line or context line. File is root-relative.
type SearchRow struct {
	Type, File, Match string
	Line              int
	Context           bool
}

// SearchPage describes an already completed snapshot. Offsets count all rows.
type SearchPage struct {
	Rows                                      []SearchRow
	TotalMatches, TotalResults, ReturnedCount int
	HasMoreResults                            bool
}

type searchSnapshot struct {
	rows    []SearchRow
	matches int
	expires time.Time
	timer   *time.Timer
}

// Each prepared grant owns its store. Checking owner also rejects a shallow
// copy of the Grant, which would otherwise share the same map and handles.
type searchStore struct {
	owner     *Grant
	mu        sync.Mutex
	snapshots map[string]*searchSnapshot
	starting  int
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
	defer s.mu.Unlock()
	s.closed = true
	for id := range s.snapshots {
		s.drop(id)
	}
}
