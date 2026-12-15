package outputlog

import (
	"strings"
	"testing"
)

func TestSnapshotSinceOpenLineAndEviction(t *testing.T) {
	r, c := timeline(t)
	add(t, r, ">>> ")
	mark, err := c.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	add(t, r, "1\n>>> ")
	s, next, err := c.Since(mark)
	if err != nil || s != "1\n>>> " {
		t.Fatal(s, next, err)
	}
	add(t, r, "2\n")
	s, _, err = c.Since(next)
	if err != nil || s != "2\n" {
		t.Fatal(s, err)
	}
	page, err := c.Read(0, nil)
	if err != nil || strings.Join(page.Lines, "|") != ">>> 1|>>> 2" {
		t.Fatal(page, err)
	}
	mark, err = c.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("x", MaxLineUnits-1) + "\n"
	for range MaxRetainedUnits/MaxLineUnits + 1 {
		appendChunks(t, r, line)
	}
	s, _, err = c.Since(mark)
	if err != nil || len(s) != MaxRetainedUnits || s != strings.Repeat(line, MaxRetainedUnits/MaxLineUnits) {
		t.Fatal(len(s), err)
	}
}

func TestPartialBlockEvictionAndSnapshot(t *testing.T) {
	r, c := timeline(t)
	// 1024 bytes per line, 64 lines per block. Force partial block
	// eviction, then read across the remaining first block boundary.
	const lineBytes = 1024
	line := strings.Repeat("q", lineBytes-1) + "\n"
	for range MaxRetainedUnits / (64 * lineBytes) {
		add(t, r, strings.Repeat(line, 64))
	}
	mark, err := c.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	add(t, r, line)
	page, err := c.Read(0, new(65))
	if err != nil || page.TotalLines != MaxRetainedUnits/lineBytes || page.EvictedLines != 1 || len(page.Lines) != 65 {
		t.Fatal(page.TotalLines, page.EvictedLines, len(page.Lines), err)
	}
	for _, v := range page.Lines {
		if v != line[:len(line)-1] {
			t.Fatal("cross-block line mismatch")
		}
	}
	got, _, err := c.Since(mark)
	if err != nil || got != line {
		t.Fatal(len(got), err)
	}
	got, _, err = c.Since(0)
	if err != nil || len(got) != MaxRetainedUnits || got != strings.Repeat(line, MaxRetainedUnits/lineBytes) {
		t.Fatal("retained byte position", len(got), err)
	}
}
