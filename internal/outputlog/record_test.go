package outputlog

import (
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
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

// Write through the same chunk limit used by the native capture path.
func appendChunks(t *testing.T, r *Record, text string) {
	t.Helper()
	for len(text) > 0 {
		n := min(len(text), MaxChunkBytes)
		for n < len(text) && !utf8.RuneStart(text[n]) {
			n--
		}
		add(t, r, text[:n])
		text = text[n:]
	}
}

func TestBoundedLinesAndUTF8(t *testing.T) {
	r, c := timeline(t)
	prefix := strings.Repeat("a", MaxLineUnits-1)
	appendChunks(t, r, prefix)
	add(t, r, "🙂\n")
	checkPage(t, c, 0, nil, Page{Lines: []string{prefix, "🙂"}, TotalLines: 2})
	full := strings.Repeat("星", MaxLineUnits)
	appendChunks(t, r, full)
	checkPage(t, c, 0, nil, Page{Lines: []string{full}, ReadFrom: 2, TotalLines: 3})
	add(t, r, "c")
	checkPage(t, c, 0, nil, Page{Lines: []string{full, "c"}, ReadFrom: 2, TotalLines: 4})
	if r.data.units != MaxLineUnits*2+5 {
		t.Fatalf("UTF-16 units %d", r.data.units)
	}
}

func TestByteBudgetAndCursorRebase(t *testing.T) {
	r, fast := timeline(t)
	slow := r.Cursor()
	const count = MaxRetainedUnits / MaxLineUnits
	lines := make([]string, count)
	for i := range lines {
		lines[i] = strings.Repeat(string(rune('a'+i)), MaxLineUnits-1)
		if i == 1 {
			// Same JS length, more UTF-8 bytes. A byte-counted budget
			// would evict early.
			lines[i] = strings.Repeat("星", MaxLineUnits-1)
		}
		appendChunks(t, r, lines[i]+"\n")
	}
	if r.data.units != MaxRetainedUnits || r.data.size <= MaxRetainedUnits {
		t.Fatal("exact capacity", r.data.units)
	}
	checkPage(t, fast, 0, new(3), Page{Lines: lines[:3], TotalLines: count, Remaining: count - 3})
	exit := exitAt(t, r, 95, 0)
	add(t, r, "END\n")
	if r.data.units != MaxRetainedUnits-MaxLineUnits+4 || r.data.lines.q.Front().first != 1 {
		t.Fatal("old block retained or miscounted")
	}
	checkPage(t, fast, -1, nil, Page{Lines: []string{"END"}, ReadFrom: count - 1, TotalLines: count, EvictedLines: 1, Exit: exit})
	checkPage(t, fast, 1, new(1), Page{Lines: lines[2:3], ReadFrom: 1, TotalLines: count, Remaining: count - 2, EvictedLines: 1, Exit: exit})
	retained := append(lines[1:], "END")
	checkPage(t, fast, 0, nil, Page{Lines: retained[2:], ReadFrom: 2, TotalLines: count, EvictedLines: 1, Exit: exit})
	checkPage(t, slow, 0, new(math.MaxInt), Page{Lines: retained, TotalLines: count, EvictedLines: 1, Exit: exit})
}

func TestBlankLinesNoArbitraryCap(t *testing.T) {
	r, c := timeline(t)
	add(t, r, "same")
	const lines = 100000
	appendChunks(t, r, strings.Repeat("\n", lines)+"same")
	want := make([]string, lines+1)
	want[0] = "same"
	want[lines] = "same"
	checkPage(t, c, 0, new(math.MaxInt), Page{Lines: want, TotalLines: lines + 1})
	checkPage(t, c, 0, nil, Page{ReadFrom: lines, TotalLines: lines + 1})
	add(t, r, "\nEND\n")
	checkPage(t, c, 0, nil, Page{Lines: []string{"same", "END"}, ReadFrom: lines, TotalLines: lines + 2})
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
