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

func TestCollectionActiveAdmission(t *testing.T) {
	c, now := collectionAtEpoch(t)
	var active [24]*Record
	for i := range active {
		active[i] = openRecord(t, c)
		add(t, active[i], "before\n")
	}
	if err := active[0].RecordExit(epoch.Add(-time.Second), 1); err != ErrInvalidExit {
		t.Fatal(err)
	}
	*now = now.Add(time.Hour)
	for _, r := range active {
		add(t, r, "after\n")
		checkPage(t, r.Cursor(), 0, nil, Page{Lines: []string{"before", "after"}, TotalLines: 2})
	}
	exitAt(t, active[0], 2, 0)
	active[1].Close()
	active[1].Close()
	openRecord(t, c)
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
	// Admission pressure cannot evict any completed output.
	var writers [24]*Record
	for i := range writers {
		writers[i] = openRecord(t, c)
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

// DC retains completed output by completion count, not elapsed time.
func TestCollectionRetentionAfterTime(t *testing.T) {
	c, now := collectionAtEpoch(t)
	r := openRecord(t, c)
	cursor := r.Cursor()
	add(t, r, "first\nsecond\n")
	checkPage(t, cursor, 0, new(1), Page{Lines: []string{"first"}, TotalLines: 2, Remaining: 1})
	exit := exitAt(t, r, 40, 7)
	*now = now.Add(24 * time.Hour)
	openRecord(t, c)
	add(t, r, "late\n")
	checkPage(t, cursor, 0, nil, Page{Lines: []string{"second", "late"}, ReadFrom: 1, TotalLines: 3, Exit: exit})
	for range MaxCompletedRecords {
		recent := openRecord(t, c)
		if err := recent.RecordExit(*now, 0); err != nil {
			t.Fatal(err)
		}
	}
	expectReleased(t, r, cursor)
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
	if r, err := c.Open(); err != ErrClosed || r != nil {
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
	var attempts [24]*Record
	start := make(chan struct{})
	for i := range attempts {
		group.Go(func() {
			<-start
			r, err := c.Open()
			if err != nil || r == nil {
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
	if len(admitted) != len(attempts) {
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
	for _, r := range admitted[1:] {
		add(t, r, "ok")
	}
}

func TestCollectionConcurrentEvictionDuringWrites(t *testing.T) {
	c, now := collectionAtEpoch(t)
	stale, writer := openRecord(t, c), openRecord(t, c)
	old := stale.Cursor()
	exitAt(t, stale, 10, 0)
	add(t, writer, "start\n")
	*now = epoch.Add(time.Hour)
	for range MaxCompletedRecords - 1 {
		r := openRecord(t, c)
		if err := r.RecordExit(*now, 0); err != nil {
			t.Fatal(err)
		}
	}
	lines := numbered("row", 64)
	var group sync.WaitGroup
	start := make(chan struct{})
	for range 8 {
		group.Go(func() {
			<-start
			r, err := c.Open()
			if err == nil {
				err = r.RecordExit(*now, 0)
			}
			if err != nil {
				t.Error(err)
			}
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
	if r, err := c.Open(); r != nil || err != ErrClosed {
		t.Fatalf("uninitialized collection admitted %p, %v", r, err)
	}
	c.Close()
	var r *Record
	if _, err := r.Cursor().Read(0, nil); err != ErrClosed {
		t.Fatalf("nil record cursor: %v", err)
	}
}
