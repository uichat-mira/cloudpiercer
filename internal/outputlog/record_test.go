package outputlog

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestInvalidEventsAreAtomic(t *testing.T) {
	r, c := timeline(t)
	add(t, r, "ahead\nopen\t")
	checkPage(t, c, 0, nil, Page{Lines: []string{"ahead", "open\t"}, TotalLines: 2})
	for _, tc := range []struct {
		text string
		err  error
	}{
		{strings.Repeat("x", MaxChunkBytes+1), ErrTooLarge},
		{"first\n\xff", ErrInvalidText},
	} {
		if err := r.Append(tc.text); err != tc.err {
			t.Fatalf("chunk error %v, want %v", err, tc.err)
		}
	}
	add(t, r, "")
	if err := r.RecordExit(epoch.Add(-time.Millisecond), 1); err != ErrInvalidExit {
		t.Fatalf("early exit: %v", err)
	}
	checkPage(t, c, 0, nil, Page{ReadFrom: 1, TotalLines: 2})
	exit := exitAt(t, r, 17, 23)
	if err := r.RecordExit(epoch.Add(time.Hour), 0); err != ErrInvalidExit {
		t.Fatalf("second exit: %v", err)
	}
	add(t, r, "end")
	checkPage(t, c, 0, nil, Page{Lines: []string{"open\tend"}, ReadFrom: 1, TotalLines: 2, Exit: exit})
}

func TestBoundedLinesAndUTF8(t *testing.T) {
	r, c := timeline(t)
	prefix := strings.Repeat("a", MaxLineBytes-1)
	add(t, r, prefix)
	add(t, r, "🙂\n")
	checkPage(t, c, 0, nil, Page{Lines: []string{prefix, "🙂"}, TotalLines: 2})
	// Exactly one maximum chunk, with no LF anywhere. Its last line is open.
	full := strings.Repeat("b", MaxLineBytes)
	add(t, r, strings.Repeat("b", MaxChunkBytes))
	checkPage(t, c, 0, nil, Page{Lines: []string{full, full, full, full}, ReadFrom: 2, TotalLines: 6})
	add(t, r, "c")
	checkPage(t, c, 0, nil, Page{Lines: []string{full, "c"}, ReadFrom: 5, TotalLines: 7})
	if r.data.size != len(prefix)+len("🙂")+2+MaxChunkBytes+4+1 {
		t.Fatalf("separator accounting: %d", r.data.size)
	}
}

func TestByteBudgetAndCursorRebase(t *testing.T) {
	r, fast := timeline(t)
	slow := r.Cursor()
	const count = MaxRetainedBytes / MaxLineBytes
	lines := make([]string, count)
	for i := range lines {
		lines[i] = strings.Repeat(string(rune('a'+i)), MaxLineBytes-1)
		add(t, r, lines[i]+"\n")
	}
	if r.data.size != MaxRetainedBytes {
		t.Fatalf("retained bytes at exact boundary: %d", r.data.size)
	}
	checkPage(t, fast, 0, new(3), Page{Lines: lines[:3], TotalLines: count, Remaining: count - 3})
	exit := exitAt(t, r, 95, 0)
	add(t, r, "END\n")
	if r.data.size != MaxRetainedBytes-MaxLineBytes+4 || r.data.lines[0] != "" {
		t.Fatal("evicted line was retained or miscounted")
	}
	checkPage(t, fast, -1, nil, Page{Lines: []string{"END"}, ReadFrom: count - 1, TotalLines: count, EvictedLines: 1, Exit: exit})
	checkPage(t, fast, 1, new(1), Page{Lines: lines[2:3], ReadFrom: 1, TotalLines: count, Remaining: count - 2, EvictedLines: 1, Exit: exit})
	retained := append(lines[1:], "END")
	checkPage(t, fast, 0, nil, Page{Lines: retained[2:], ReadFrom: 2, TotalLines: count, EvictedLines: 1, Exit: exit})
	checkPage(t, slow, 0, new(math.MaxInt), Page{Lines: retained, TotalLines: count, EvictedLines: 1, Exit: exit})
}

func TestBlankLineBudgetAndWrap(t *testing.T) {
	r, c := timeline(t)
	add(t, r, "same")
	checkPage(t, c, 0, nil, Page{Lines: []string{"same"}, TotalLines: 1})
	add(t, r, strings.Repeat("\n", MaxRetainedLines)+"same")
	want := make([]string, MaxRetainedLines)
	want[len(want)-1] = "same"
	checkPage(t, c, 0, new(math.MaxInt), Page{Lines: want, TotalLines: MaxRetainedLines, EvictedLines: 1})
	checkPage(t, c, 0, nil, Page{ReadFrom: MaxRetainedLines - 1, TotalLines: MaxRetainedLines, EvictedLines: 1})
	add(t, r, strings.Repeat("\n", 2*MaxRetainedLines)+"END\n")
	want[len(want)-1] = "END"
	checkPage(t, c, 0, new(math.MaxInt), Page{Lines: want, TotalLines: MaxRetainedLines, EvictedLines: 2*MaxRetainedLines + 1})
}

func TestRecordIsolationAndClose(t *testing.T) {
	a, c := timeline(t)
	b, other := timeline(t)
	add(t, a, "private\ntext")
	add(t, b, "separate\n")
	exit := exitAt(t, a, 22, 2)
	want := Page{Lines: []string{"private", "text"}, TotalLines: 2, Exit: exit}
	got := checkPage(t, c, 0, nil, want)
	got.Lines[0], got.Lines[1], got.Exit.Code = "changed", "changed", 0
	checkPage(t, a.Cursor(), 0, nil, want)
	checkPage(t, other, 0, nil, Page{Lines: []string{"separate"}, TotalLines: 1})
	a.Close()
	a.Close()
	if a.data != nil || a.Append("new") != ErrClosed || a.RecordExit(epoch, 0) != ErrClosed {
		t.Fatal("closed record still retains state or accepts events")
	}
	for _, cursor := range []*Cursor{c, a.Cursor(), {}} {
		page, err := cursor.Read(-1, nil)
		if err != ErrClosed || page.Lines != nil || page.Exit != nil || page.TotalLines != 0 {
			t.Fatalf("read after cleanup: %#v, %v", page, err)
		}
	}
	add(t, b, "still here\n")
	checkPage(t, other, 0, nil, Page{Lines: []string{"still here"}, ReadFrom: 1, TotalLines: 2})
}

// Native shell output includes terminal escapes and control bytes. They
// are data, not an invalid stream that should terminate a live process.
func TestTerminalControlBytesPreserved(t *testing.T) {
	r, c := timeline(t)
	text := "\x1b[31mred\x1b[0m\x00\b"
	add(t, r, text)
	checkPage(t, c, 0, nil, Page{Lines: []string{text}, TotalLines: 1})
}
