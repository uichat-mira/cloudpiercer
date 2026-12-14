package outputlog

import (
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestIndependentCursorsDuringAppend(t *testing.T) {
	r, first := timeline(t)
	readers := []*Cursor{first, r.Cursor(), r.Cursor(), r.Cursor()}
	seen := make([]int, len(readers))
	const batch = 3
	lines := numbered("row", 24*batch)
	for i := 0; i < len(lines); i += batch {
		var wg sync.WaitGroup
		wg.Go(func() {
			if err := r.Append(strings.Join(lines[i:i+batch], "\n") + "\n"); err != nil {
				t.Error(err)
			}
		})
		for j, c := range readers {
			wg.Go(func() {
				p, err := c.Read(0, new(j+1))
				if err != nil || (p.TotalLines != i && p.TotalLines != i+batch) {
					t.Errorf("reader %d observed partial append: %#v, %v", j, p, err)
					return
				}
				end := min(seen[j]+j+1, p.TotalLines)
				if p.ReadFrom != seen[j] || p.Remaining != p.TotalLines-end || !slices.Equal(p.Lines, lines[seen[j]:end]) {
					t.Errorf("reader %d lost its place at %d: %#v", j, seen[j], p)
				}
				seen[j] = end
			})
		}
		wg.Wait()
	}
	exit := exitAt(t, r, 81, 0)
	for j, c := range readers {
		checkPage(t, c, 0, nil, Page{Lines: lines[seen[j]:], TotalLines: len(lines), ReadFrom: seen[j], Exit: exit})
		checkPage(t, c, 0, nil, Page{ReadFrom: len(lines), TotalLines: len(lines), Exit: exit})
	}
}

func TestSharedCursorConsumesOnce(t *testing.T) {
	r, c := timeline(t)
	lines := numbered("item", 16)
	add(t, r, strings.Join(lines, "\n")+"\n")
	results := make(chan Page, len(lines))
	var wg sync.WaitGroup
	for range lines {
		wg.Go(func() {
			p, err := c.Read(0, new(1))
			if err != nil {
				t.Error(err)
			}
			results <- p
		})
	}
	wg.Wait()
	close(results)
	seen := make([]bool, len(lines))
	for p := range results {
		if len(p.Lines) != 1 || seen[p.ReadFrom] || p.Lines[0] != lines[p.ReadFrom] {
			t.Fatalf("unexpected shared page: %#v", p)
		}
		seen[p.ReadFrom] = true
	}
	checkPage(t, c, 0, nil, Page{ReadFrom: len(lines), TotalLines: len(lines)})
}

func TestCloseDuringEvents(t *testing.T) {
	r, c := timeline(t)
	add(t, r, "before\n")
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, operation := range []func() error{
		func() error { return r.Append("after\n") },
		func() error { return r.RecordExit(epoch, 0) },
		func() error { _, err := c.Read(0, nil); return err },
		func() error { r.Close(); return nil },
	} {
		wg.Go(func() {
			<-start
			if err := operation(); err != nil && err != ErrClosed {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	if _, err := c.Read(0, nil); err != ErrClosed || r.data != nil {
		t.Fatalf("record still accessible after close: %v", err)
	}
}
