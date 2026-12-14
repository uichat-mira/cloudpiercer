package outputlog

import (
	"sync"
	"testing"
	"time"
)

func collectionAtEpoch(t *testing.T) (*Collection, *time.Time) {
	t.Helper()
	now := epoch
	c := NewCollection(func() time.Time { return now })
	t.Cleanup(c.Close)
	return c, &now
}

func openRecord(t *testing.T, c *Collection) *Record {
	t.Helper()
	r, err := c.Open()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func expectReleased(t *testing.T, r *Record, old *Cursor) {
	t.Helper()
	for _, reader := range []*Cursor{old, r.Cursor()} {
		if p, err := reader.Read(0, nil); err != ErrClosed || p.Lines != nil || p.Exit != nil {
			t.Fatalf("released record returned %+v, %v", p, err)
		}
	}
	if r.Append("late") != ErrClosed || r.RecordExit(epoch, 1) != ErrClosed || r.data != nil {
		t.Fatal("released record retained a buffer or accepted an event")
	}
}

func TestCollectionActiveCapacity(t *testing.T) {
	c, now := collectionAtEpoch(t)
	var active [MaxActiveRecords]*Record
	for i := range active {
		active[i] = openRecord(t, c)
		add(t, active[i], "before\n")
	}
	full := func() {
		t.Helper()
		if r, err := c.Open(); r != nil || err != ErrCapacity {
			t.Fatalf("full collection admitted %p, %v", r, err)
		}
	}
	full()
	if err := active[0].RecordExit(epoch.Add(-time.Second), 1); err != ErrInvalidExit {
		t.Fatalf("invalid exit: %v", err)
	}
	full()
	*now = now.Add(2 * ExitRetention)
	if n := c.Prune(); n != 0 {
		t.Fatalf("removed %d active records", n)
	}
	full()
	for _, r := range active {
		add(t, r, "after\n")
		checkPage(t, r.Cursor(), 0, nil, Page{Lines: []string{"before", "after"}, TotalLines: 2})
	}
	exitAt(t, active[0], 2, 0)
	openRecord(t, c)
	full()
	active[1].Close()
	active[1].Close()
	openRecord(t, c)
	full()
}

// DC v0.3.5 src/terminal-manager.ts:409-425 evicts by completion order.
// Use one clock tick, reversed creation order and unrelated event times.
func TestCollectionLastHundredExits(t *testing.T) {
	c, _ := collectionAtEpoch(t)
	writer := openRecord(t, c)
	second := openRecord(t, c)
	first := openRecord(t, c)
	reader := first.Cursor()
	add(t, first, "first\n")
	exitAt(t, first, 9000, 0)
	add(t, second, "second\n")
	secondExit := exitAt(t, second, 1, 1)
	var middle *Record
	for i := 2; i < 100; i++ {
		r := openRecord(t, c)
		exitAt(t, r, 0, 0)
		if i == 50 {
			middle = r
		}
	}
	// Fill both budgets at once. Admission pressure alone must not evict
	// completed output or allow a ninth writer.
	var writers [MaxActiveRecords - 1]*Record
	for i := range writers {
		writers[i] = openRecord(t, c)
	}
	if r, err := c.Open(); err != ErrCapacity || r != nil {
		t.Fatalf("both budgets full: %p, %v", r, err)
	}
	// Neither access nor late text promotes the oldest entry.
	add(t, first, "late\n")
	checkPage(t, reader, 0, nil, Page{Lines: []string{"first", "late"}, TotalLines: 2, Exit: &Exit{RuntimeMS: 9000}})
	if err := first.RecordExit(epoch, 0); err != ErrInvalidExit {
		t.Fatalf("duplicate exit: %v", err)
	}
	exitAt(t, writers[0], 0, 0)
	expectReleased(t, first, reader)
	// An explicit release frees exactly one completed slot.
	middle.Close()
	middle.Close()
	exitAt(t, openRecord(t, c), 0, 0)
	checkPage(t, second.Cursor(), 0, nil, Page{Lines: []string{"second"}, TotalLines: 1, Exit: secondExit})
	exitAt(t, openRecord(t, c), 0, 0)
	expectReleased(t, second, second.Cursor())
	add(t, writer, "still active\n")
	checkPage(t, writer.Cursor(), 0, nil, Page{Lines: []string{"still active"}, TotalLines: 1})
	for _, r := range writers[1:] {
		add(t, r, "also active")
	}
}

func TestCollectionExpiryBoundary(t *testing.T) {
	c, now := collectionAtEpoch(t)
	r := openRecord(t, c)
	cursor := r.Cursor()
	add(t, r, "first\nsecond\n")
	checkPage(t, cursor, 0, new(1), Page{Lines: []string{"first"}, TotalLines: 2, Remaining: 1})
	// A delayed notification sets the retention origin. The event timestamp
	// determines the runtime only.
	*now = now.Add(2 * ExitRetention)
	exit := exitAt(t, r, 40, 7)
	*now = now.Add(ExitRetention - time.Nanosecond)
	if n := c.Prune(); n != 0 {
		t.Fatalf("pruned %d records before expiry", n)
	}
	add(t, r, "late\n")
	checkPage(t, cursor, 0, nil, Page{Lines: []string{"second", "late"}, ReadFrom: 1, TotalLines: 3, Exit: exit})
	*now = now.Add(time.Nanosecond)
	// No intervening prune. The existing cursor itself must observe expiry.
	expectReleased(t, r, cursor)
	if n := c.Prune(); n != 0 {
		t.Fatalf("record released twice: %d", n)
	}
}

func TestCollectionExpiryPaths(t *testing.T) {
	for _, op := range []string{"append", "exit", "admit", "complete", "prune"} {
		t.Run(op, func(t *testing.T) {
			c, now := collectionAtEpoch(t)
			old, recent, writer := openRecord(t, c), openRecord(t, c), openRecord(t, c)
			cursor := old.Cursor()
			exitAt(t, old, 3600000, 0) // future event time cannot extend retention
			*now = now.Add(time.Second)
			exit := exitAt(t, recent, 20, 3)
			*now = epoch.Add(ExitRetention)
			switch op {
			case "append":
				if err := old.Append("stale"); err != ErrClosed {
					t.Fatalf("late append after expiry: %v", err)
				}
			case "exit":
				if err := old.RecordExit(epoch, 0); err != ErrClosed {
					t.Fatalf("another exit after expiry: %v", err)
				}
			case "admit":
				openRecord(t, c)
			case "complete":
				exitAt(t, writer, 50, 0)
			case "prune":
				if n := c.Prune(); n != 1 {
					t.Fatalf("pruned %d records, want 1", n)
				}
			}
			if old.data != nil {
				t.Fatal("expired buffer still pinned")
			}
			expectReleased(t, old, cursor)
			checkPage(t, recent.Cursor(), 0, nil, Page{Exit: exit})
			*now = now.Add(time.Second)
			if n := c.Prune(); n != 1 {
				t.Fatalf("second deadline removed %d records, want 1", n)
			}
			add(t, writer, "independent")
		})
	}
}

func TestCollectionCloseIsolation(t *testing.T) {
	c, _ := collectionAtEpoch(t)
	other, _ := collectionAtEpoch(t)
	active := openRecord(t, c)
	done := openRecord(t, c)
	independent := openRecord(t, other)
	add(t, done, "one\n")
	exitAt(t, done, 2, 0)
	activeCursor, doneCursor := active.Cursor(), done.Cursor()
	alias := *c
	alias.Close()
	c.Close()
	if r, err := c.Open(); err != ErrClosed || r != nil || c.Prune() != 0 {
		t.Fatalf("closed collection admitted %p, %v", r, err)
	}
	expectReleased(t, active, activeCursor)
	expectReleased(t, done, doneCursor)
	add(t, independent, "two\n")
	checkPage(t, independent.Cursor(), 0, nil, Page{Lines: []string{"two"}, TotalLines: 1})
	copyOfRecord := *independent
	cursor := copyOfRecord.Cursor()
	copyOfRecord.Close()
	copyOfRecord = *openRecord(t, other)
	add(t, &copyOfRecord, "replacement\n")
	expectReleased(t, independent, cursor)
	checkPage(t, copyOfRecord.Cursor(), 0, nil, Page{Lines: []string{"replacement"}, TotalLines: 1})
}

func TestCollectionConcurrentAdmissionAndRelease(t *testing.T) {
	c, _ := collectionAtEpoch(t)
	var group sync.WaitGroup
	var attempts [MaxActiveRecords * 3]*Record
	start := make(chan struct{})
	for i := range attempts {
		group.Go(func() {
			<-start
			r, err := c.Open()
			if !(err == nil && r != nil || err == ErrCapacity && r == nil) {
				t.Errorf("unexpected admission result %p, %v", r, err)
			}
			attempts[i] = r
		})
	}
	close(start)
	group.Wait()
	var admitted []*Record
	for _, r := range attempts {
		if r != nil {
			admitted = append(admitted, r)
		}
	}
	if len(admitted) != MaxActiveRecords {
		t.Fatalf("admitted %d records", len(admitted))
	}
	victim := admitted[0]
	cursor := victim.Cursor()
	for range 8 {
		group.Go(victim.Close)
	}
	group.Wait()
	expectReleased(t, victim, cursor)
	openRecord(t, c)
	if r, err := c.Open(); r != nil || err != ErrCapacity {
		t.Fatalf("one release freed multiple slots: %p, %v", r, err)
	}
	for _, r := range admitted[1:] {
		add(t, r, "ok")
	}
}

func TestCollectionConcurrentPruneDuringWrites(t *testing.T) {
	c, now := collectionAtEpoch(t)
	stale, writer := openRecord(t, c), openRecord(t, c)
	old := stale.Cursor()
	exitAt(t, stale, 10, 0)
	add(t, writer, "start\n")
	*now = epoch.Add(ExitRetention)
	lines := numbered("row", 64)
	var group sync.WaitGroup
	start := make(chan struct{})
	var removed [8]int
	for i := range removed {
		group.Go(func() {
			<-start
			removed[i] = c.Prune()
		})
	}
	group.Go(func() {
		<-start
		for _, line := range lines {
			if err := writer.Append(line + "\n"); err != nil {
				t.Error(err)
				return
			}
		}
	})
	close(start)
	group.Wait()
	total := 0
	for _, n := range removed {
		total += n
	}
	if total != 1 {
		t.Fatalf("concurrent prune released %d records", total)
	}
	expectReleased(t, stale, old)
	add(t, writer, "finish\n")
	want := append([]string{"start"}, lines...)
	want = append(want, "finish")
	checkPage(t, writer.Cursor(), 0, nil, Page{Lines: want, TotalLines: len(want)})
}

func TestCollectionConcurrentClose(t *testing.T) {
	c, _ := collectionAtEpoch(t)
	active, done := openRecord(t, c), openRecord(t, c)
	add(t, done, "ready\n")
	exitAt(t, done, 1, 0)
	ready, live := done.Cursor(), active.Cursor()
	var group sync.WaitGroup
	var newcomer *Record
	start := make(chan struct{})
	for _, op := range []func() error{
		func() error { c.Close(); return nil },
		func() error { c.Close(); return nil },
		func() error { done.Close(); return nil },
		func() error { c.Prune(); return nil },
		func() error { _, err := ready.Read(0, nil); return err },
		func() error { return active.Append("more") },
		func() error { return active.RecordExit(epoch, 0) },
		func() error { var err error; newcomer, err = c.Open(); return err },
	} {
		group.Go(func() {
			<-start
			if err := op(); err != nil && err != ErrClosed {
				t.Error(err)
			}
		})
	}
	close(start)
	group.Wait()
	expectReleased(t, done, ready)
	expectReleased(t, active, live)
	if newcomer != nil {
		expectReleased(t, newcomer, newcomer.Cursor())
	}
	if r, err := c.Open(); err != ErrClosed || r != nil {
		t.Fatalf("collection reopened after close: %p, %v", r, err)
	}
}

func TestCollectionZeroValue(t *testing.T) {
	var c Collection
	if r, err := c.Open(); r != nil || err != ErrClosed || c.Prune() != 0 {
		t.Fatalf("uninitialized collection admitted %p, %v", r, err)
	}
	c.Close()
	var r *Record
	if _, err := r.Cursor().Read(0, nil); err != ErrClosed {
		t.Fatalf("nil record cursor: %v", err)
	}
}
