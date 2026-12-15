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
	n := int(end - mark)
	var chunks []string
	if len(b.open) > 0 {
		start := max(0, len(b.open)-n)
		chunks = append(chunks, string(b.open[start:]))
		n -= len(b.open) - start
	}
	for i := b.count - 1; i >= 0 && n > 0; i-- {
		line := b.lines[(b.head+i)%len(b.lines)]
		if n <= len(line)+1 {
			chunks = append(chunks, line[min(len(line), len(line)+1-n):]+"\n")
			n = 0
		} else {
			chunks = append(chunks, line+"\n")
			n -= len(line) + 1
		}
	}
	var out strings.Builder
	out.Grow(int(end - mark))
	for i := len(chunks) - 1; i >= 0; i-- {
		out.WriteString(chunks[i])
	}
	return out.String(), end, nil
}
