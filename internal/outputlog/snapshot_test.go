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
	for range MaxRetainedLines + 10 {
		add(t, r, "x\n")
	}
	s, _, err = c.Since(mark)
	if err != nil || s != strings.Repeat("x\n", MaxRetainedLines) {
		t.Fatal(len(s), err)
	}
}
