package outputlog

import (
	"strings"
)

// Snapshot is the absolute byte position in the existing joined output,
// including evicted text. It does not advance the pagination cursor.
func (c *Cursor) Snapshot() (uint64, error) {
	b := c.record.lock()
	if b == nil {
		return 0, ErrClosed
	}
	defer c.record.mu.Unlock()
	return b.evictedBytes + uint64(b.size), nil
}

// Since retrieves the retained suffix after mark without consuming a page.
// Only the necessary lines are traversed; an open line may grow between calls.
func (c *Cursor) Since(mark uint64) (string, uint64, error) {
	b := c.record.lock()
	if b == nil {
		return "", mark, ErrClosed
	}
	defer c.record.mu.Unlock()
	end := b.evictedBytes + uint64(b.size)
	if mark >= end {
		return "", end, nil
	}
	mark = max(mark, b.evictedBytes)
	var out strings.Builder
	out.Grow(int(end - mark))
	b.lines.writeSince(&out, mark)
	openStart := end - uint64(len(b.open))
	if mark < end {
		start := max(mark, openStart) - openStart
		out.Write(b.open[start:])
	}
	return out.String(), end, nil
}
