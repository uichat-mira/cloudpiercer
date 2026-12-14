package outputlog

import (
	"context"
	"time"
)

// MaxWait bounds one observation independently of the writer's lifetime.
// See DC v0.3.5 terminal-manager.ts getProcessWaitLimit.
const MaxWait = 50 * time.Second

// ReadNext waits for unread text or an exit, then consumes one continuation
// page. Explicit offsets remain immediate via Read. A canceled or timed-out
// wait returns the context error without consuming output or ending the record.
func (c *Cursor) ReadNext(ctx context.Context, length *int) (Page, error) {
	ctx, cancel := context.WithTimeout(ctx, MaxWait)
	defer cancel()
	for {
		page, changed, err := c.nextOrWait(ctx, length)
		if changed == nil {
			return page, err
		}
		select {
		case <-ctx.Done():
			return Page{}, ctx.Err()
		case <-changed:
			// Another reader of the same cursor may already have consumed it.
		}
	}
}

// Arm the notification under the read lock so an event cannot be lost
// between checking for output and blocking.
func (c *Cursor) nextOrWait(ctx context.Context, length *int) (Page, <-chan struct{}, error) {
	r := c.record
	b := r.lock()
	if b == nil {
		return Page{}, nil, ErrClosed
	}
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Page{}, nil, err
	}
	page, err := c.readLocked(b, 0, length)
	if err != nil || len(page.Lines) > 0 || page.Exit != nil || (length != nil && *length == 0) {
		return page, nil, err
	}
	if b.changed == nil {
		b.changed = make(chan struct{})
	}
	return Page{}, b.changed, nil
}

// These operations run under the record (or collection) lock.
func (b *buffer) notify() {
	if b.changed != nil {
		close(b.changed)
		b.changed = nil
	}
}

func (r *recordState) release() {
	r.data.notify()
	r.data = nil
}
