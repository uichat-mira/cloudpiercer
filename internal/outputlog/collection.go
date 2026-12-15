package outputlog

import (
	"slices"
	"sync"
	"time"
)

const (
	// DC v0.3.5 terminal-manager.ts:409-425 keeps the last 100 exits,
	// ordered by arrival of the exit notification, without read promotion.
	MaxCompletedRecords = 100
)

// Collection owns a in-memory timelines with a bounded completed history. Copies refer to the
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

// Open admits a new active record without displacing an existing record.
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
	r := newRecord(now, c.collection)
	c.active[r.recordState] = struct{}{}
	return r, nil
}

// Close releases all buffers, including active ones, and prevents admission.
func (c *Collection) Close() {
	if c.collection == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for r := range c.active {
		r.release()
	}
	for _, r := range c.completed {
		r.release()
	}
	c.active, c.completed, c.now = nil, nil, nil
}

// All membership changes run under the shared lock.
func (c *collection) complete(r *recordState) {
	delete(c.active, r)
	if len(c.completed) == MaxCompletedRecords {
		c.completed[0].release()
		c.completed = slices.Delete(c.completed, 0, 1)
	}
	c.completed = append(c.completed, r)
}

func (c *collection) remove(r *recordState) {
	if r.data.exit == nil {
		delete(c.active, r)
		return
	}
	c.completed = slices.DeleteFunc(c.completed, func(other *recordState) bool { return other == r })
}
