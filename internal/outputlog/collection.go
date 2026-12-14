package outputlog

import (
	"errors"
	"slices"
	"sync"
	"time"
)

const (
	// DC v0.3.5 terminal-manager.ts:409-425 keeps the last 100 exits,
	// ordered by arrival of the exit notification, without read promotion.
	MaxCompletedRecords = 100

	// Local policy. Together with MaxRetainedBytes this bounds the retained
	// text per collection to 27 MiB, independent of the number of cursors.
	MaxActiveRecords = 8
	ExitRetention    = 5 * time.Minute
)

var ErrCapacity = errors.New("active output record limit reached")

// Collection owns a bounded set of in-memory timelines. Copies refer to the
// same set. The zero value is closed.
type Collection struct{ *collection }

type collection struct {
	// One lock orders reads, writes and removal. Allocate it separately so a
	// stale cursor retains neither this collection nor other records.
	mu        *sync.Mutex
	now       func() time.Time
	active    map[*recordState]struct{}
	completed []*recordState // oldest exit first
}

// NewCollection uses now for admission and retention, independently of the
// timestamps supplied to RecordExit. The clock must not call back into this
// collection. A nil clock selects time.Now.
func NewCollection(now func() time.Time) *Collection {
	if now == nil {
		now = time.Now
	}
	return &Collection{&collection{
		mu: new(sync.Mutex), now: now, active: make(map[*recordState]struct{}),
	}}
}

// Open admits a new active record or fails without displacing an active writer.
func (c *Collection) Open() (*Record, error) {
	if c.collection == nil {
		return nil, ErrClosed
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active == nil {
		return nil, ErrClosed
	}
	now := c.now()
	c.expire(now)
	if len(c.active) >= MaxActiveRecords {
		return nil, ErrCapacity
	}
	r := newRecord(now, c.collection)
	c.active[r.recordState] = struct{}{}
	return r, nil
}

// Prune releases expired records even when no one is accessing their output.
// No background worker or timer is required.
func (c *Collection) Prune() int {
	if c.collection == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.completed) == 0 {
		return 0
	}
	return c.expire(c.now())
}

// Close releases all buffers, including active ones, and prevents admission.
func (c *Collection) Close() {
	if c.collection == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for r := range c.active {
		r.data = nil
	}
	for _, r := range c.completed {
		r.data = nil
	}
	c.active, c.completed, c.now = nil, nil, nil
}

// All membership changes run under the shared lock.
func (c *collection) complete(r *recordState) {
	now := c.now()
	c.expire(now)
	delete(c.active, r)
	if len(c.completed) == MaxCompletedRecords {
		c.completed[0].data = nil
		c.completed = slices.Delete(c.completed, 0, 1)
	}
	r.data.expires = now.Add(ExitRetention)
	c.completed = append(c.completed, r)
}

func (c *collection) expire(now time.Time) int {
	before := len(c.completed)
	c.completed = slices.DeleteFunc(c.completed, func(r *recordState) bool {
		if now.Before(r.data.expires) {
			return false
		}
		r.data = nil
		return true
	})
	return before - len(c.completed)
}

func (c *collection) remove(r *recordState) {
	if r.data.exit == nil {
		delete(c.active, r)
		return
	}
	c.completed = slices.DeleteFunc(c.completed, func(other *recordState) bool { return other == r })
}
