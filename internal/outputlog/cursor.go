package outputlog

// Cursor is bound to one record. Reads on the same cursor serialize with
// appends, exits and closure under the record lock.
type Cursor struct {
	record   Record
	next     uint64 // absolute line number, including evicted lines
	openSeen int    // bytes last returned from the unfinished line at next
}

// Cursor starts an independent reader at the oldest retained line. A record
// does not keep a list of readers or a copy of the text each one has seen.
func (r *Record) Cursor() *Cursor {
	if r == nil {
		return &Cursor{}
	}
	return &Cursor{record: *r}
}

// Page indexes the retained lines from zero. Exit is nil until RecordExit.
// The read count is len(Lines). The caller owns the returned slice and Exit.
type Page struct {
	Lines                           []string
	TotalLines, ReadFrom, Remaining int
	EvictedLines                    uint64
	Exit                            *Exit
}

// Read is immediate. Offset zero continues reading. A positive offset is an
// absolute position in the retained buffer, a negative one counts from its
// end. Both explicit modes leave the cursor unchanged and honor length.
// Nil length selects 1000 lines. An explicit zero consumes nothing.
func (c *Cursor) Read(offset int, length *int) (Page, error) {
	r := c.record
	b := r.lock()
	if b == nil {
		return Page{}, ErrClosed
	}
	defer r.mu.Unlock()
	return c.readLocked(b, offset, length)
}

func (c *Cursor) readLocked(b *buffer, offset int, length *int) (Page, error) {
	limit := defaultLength
	if length != nil {
		limit = *length
	}
	if limit < 0 {
		return Page{}, ErrInvalidLength
	}

	total := b.total()
	start, end := offset, total
	switch {
	case offset < 0:
		start = max(0, total+offset)
	case offset == 0:
		start = int(max(c.next, b.evicted) - b.evicted)
		// An open line only grows. Its identity and byte length suffice
		// to suppress an unchanged repeat, even after a ring wrap.
		if c.next == b.evicted+uint64(b.count) && c.openSeen == len(b.open) {
			end = b.count
		}
	}
	available := max(0, end-start)
	n := min(limit, available)
	page := Page{
		Lines: make([]string, n), TotalLines: total, ReadFrom: start,
		Remaining: available - n, EvictedLines: b.evicted,
	}
	if b.exit != nil {
		page.Exit = new(*b.exit)
	}
	for i := range page.Lines {
		line := start + i
		if line == b.count {
			page.Lines[i] = string(b.open)
		} else {
			page.Lines[i] = string(b.lines.at(b.evicted + uint64(line)))
		}
	}
	if offset == 0 && n != 0 {
		// Stay on an unfinished line so that extending or terminating it
		// makes the full line visible again, including after exit.
		to := start + n
		c.next = b.evicted + uint64(min(to, b.count))
		c.openSeen = 0
		if to > b.count {
			c.openSeen = len(b.open)
		}
	}
	return page, nil
}
