package outputlog

import (
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Synthetic event sequences based on Desktop Commander v0.3.5
// test-read-completed-process.js and test-process-pagination.js.
// See docs/evidence/rel019 for the pinned sources and comparison boundary.
var epoch = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

func timeline(t *testing.T) (*Record, *Cursor) {
	t.Helper()
	r := New(epoch)
	t.Cleanup(r.Close)
	return r, r.Cursor()
}

func add(t *testing.T, r *Record, text string) {
	t.Helper()
	if err := r.Append(text); err != nil {
		t.Fatal(err)
	}
}

func exitAt(t *testing.T, r *Record, ms int64, code int) *Exit {
	t.Helper()
	if err := r.RecordExit(epoch.Add(time.Duration(ms)*time.Millisecond), code); err != nil {
		t.Fatal(err)
	}
	return &Exit{Code: code, RuntimeMS: ms}
}

func checkPage(t *testing.T, c *Cursor, offset int, length *int, want Page) Page {
	t.Helper()
	got, err := c.Read(offset, length)
	if err != nil {
		t.Fatal(err)
	}
	if want.Lines == nil {
		want.Lines = []string{}
	}
	if !reflect.DeepEqual(got.Exit, want.Exit) {
		t.Fatalf("offset %d: exit %+v, want %+v", offset, got.Exit, want.Exit)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("offset %d: got %.500v, want %.500v", offset, got, want)
	}
	return got
}

func numbered(prefix string, count int) []string {
	lines := make([]string, count)
	for i := range lines {
		lines[i] = prefix + strconv.Itoa(i)
	}
	return lines
}

func TestReadCompletedOutput(t *testing.T) {
	for _, tc := range []struct {
		text string
		ms   int64
		code int
	}{
		{"SUCCESS MESSAGE", 250, 0},
		{"IMMEDIATE OUTPUT", 0, 0},
		{"final message", 37, 7},
	} {
		t.Run(tc.text, func(t *testing.T) {
			r, c := timeline(t)
			add(t, r, tc.text+"\n")
			exit := exitAt(t, r, tc.ms, tc.code)
			want := Page{Lines: []string{tc.text}, TotalLines: 1, Exit: exit}
			checkPage(t, c, 0, nil, want)
			checkPage(t, c, 0, nil, Page{ReadFrom: 1, TotalLines: 1, Exit: exit})
			checkPage(t, c, -1, nil, want)
		})
	}
}

func TestContinueAcrossExit(t *testing.T) {
	r, c := timeline(t)
	checkPage(t, c, 0, nil, Page{})
	add(t, r, "tick0\ntick1\n")
	checkPage(t, c, 0, nil, Page{Lines: []string{"tick0", "tick1"}, TotalLines: 2})
	add(t, r, "tick2\ntick3\n")
	checkPage(t, c, 0, new(1), Page{Lines: []string{"tick2"}, ReadFrom: 2, TotalLines: 4, Remaining: 1})
	exit := exitAt(t, r, 129, 0)
	checkPage(t, c, 0, nil, Page{Lines: []string{"tick3"}, ReadFrom: 3, TotalLines: 4, Exit: exit})
	add(t, r, "late\n")
	checkPage(t, c, 0, nil, Page{Lines: []string{"late"}, ReadFrom: 4, TotalLines: 5, Exit: exit})
	checkPage(t, c, 0, nil, Page{ReadFrom: 5, TotalLines: 5, Exit: exit})
}

func TestExitBeforeAnyText(t *testing.T) {
	r, c := timeline(t)
	exit := exitAt(t, r, 0, 0)
	checkPage(t, c, 0, nil, Page{Exit: exit})
	checkPage(t, c, -5, nil, Page{Exit: exit})
	add(t, r, "late\n")
	checkPage(t, c, 0, nil, Page{Lines: []string{"late"}, TotalLines: 1, Exit: exit})
}

func TestExplicitPagesPreserveCursor(t *testing.T) {
	r, c := timeline(t)
	lines := numbered("line", 100)
	add(t, r, strings.Join(lines[:10], "\n")+"\n")
	checkPage(t, c, 5, new(3), Page{Lines: []string{"line5", "line6", "line7"}, ReadFrom: 5, TotalLines: 10, Remaining: 2})
	checkPage(t, c, 0, new(2), Page{Lines: lines[:2], TotalLines: 10, Remaining: 8})
	add(t, r, strings.Join(lines[10:20], "\n")+"\n")
	checkPage(t, c, -5, nil, Page{Lines: lines[15:20], ReadFrom: 15, TotalLines: 20})
	checkPage(t, c, -5, new(2), Page{Lines: []string{"line15", "line16"}, ReadFrom: 15, TotalLines: 20, Remaining: 3})
	add(t, r, strings.Join(lines[20:], "\n")+"\n")
	checkPage(t, c, 1, new(10), Page{Lines: lines[1:11], ReadFrom: 1, TotalLines: 100, Remaining: 89})
	checkPage(t, c, 0, nil, Page{Lines: lines[2:], ReadFrom: 2, TotalLines: 100})
}

func TestAbsoluteRereadAfterConsumption(t *testing.T) {
	r, c := timeline(t)
	lines := numbered("data", 5)
	add(t, r, strings.Join(lines, "\n")+"\n")
	checkPage(t, c, 0, nil, Page{Lines: lines, TotalLines: 5})
	checkPage(t, c, 1, new(3), Page{Lines: []string{"data1", "data2", "data3"}, ReadFrom: 1, TotalLines: 5, Remaining: 1})
	checkPage(t, c, 0, nil, Page{ReadFrom: 5, TotalLines: 5})
}

func TestTrailingNewlineCounts(t *testing.T) {
	r, c := timeline(t)
	add(t, r, "done\n")
	done := Page{Lines: []string{"done"}, TotalLines: 1}
	checkPage(t, c, 0, nil, done)
	checkPage(t, c, 0, nil, Page{ReadFrom: 1, TotalLines: 1})
	checkPage(t, c, -5, nil, done)
	exit := exitAt(t, r, 10, 0)
	empty := Page{ReadFrom: 1, TotalLines: 1, Exit: exit}
	checkPage(t, c, 0, nil, empty)
	checkPage(t, c, 1, new(5), empty)
}

func TestUnfinishedLine(t *testing.T) {
	r, c := timeline(t)
	add(t, r, "a\r\n\n未")
	checkPage(t, c, 0, new(2), Page{Lines: []string{"a\r", ""}, TotalLines: 3, Remaining: 1})
	open := Page{Lines: []string{"未"}, ReadFrom: 2, TotalLines: 3}
	checkPage(t, c, 0, nil, open)
	checkPage(t, c, -1, nil, open)
	checkPage(t, c, 0, nil, Page{ReadFrom: 2, TotalLines: 3})
	exit := exitAt(t, r, 42, 0)
	checkPage(t, c, 0, nil, Page{ReadFrom: 2, TotalLines: 3, Exit: exit})
	add(t, r, "完")
	extended := Page{Lines: []string{"未完"}, ReadFrom: 2, TotalLines: 3, Exit: exit}
	checkPage(t, c, 2, nil, extended)
	checkPage(t, c, 0, nil, extended)
	checkPage(t, c, 0, nil, Page{ReadFrom: 2, TotalLines: 3, Exit: exit})
	add(t, r, "\n未完")
	checkPage(t, c, 0, new(1), Page{Lines: []string{"未完"}, ReadFrom: 2, TotalLines: 4, Remaining: 1, Exit: exit})
	// Same text, different logical line, even at a page boundary.
	checkPage(t, c, 0, nil, Page{Lines: []string{"未完"}, ReadFrom: 3, TotalLines: 4, Exit: exit})
	add(t, r, "\n")
	checkPage(t, c, 0, nil, Page{Lines: []string{"未完"}, ReadFrom: 3, TotalLines: 4, Exit: exit})
	checkPage(t, c, 0, nil, Page{ReadFrom: 4, TotalLines: 4, Exit: exit})
}

func TestPageLimits(t *testing.T) {
	r, c := timeline(t)
	lines := numbered("n", 1001)
	add(t, r, strings.Join(lines, "\n")+"\n")
	if _, err := c.Read(0, new(-1)); err != ErrInvalidLength {
		t.Fatalf("negative length: %v", err)
	}
	checkPage(t, c, 0, new(0), Page{TotalLines: 1001, Remaining: 1001})
	checkPage(t, c, math.MaxInt, new(math.MaxInt), Page{ReadFrom: math.MaxInt, TotalLines: 1001})
	checkPage(t, c, math.MinInt, new(math.MaxInt), Page{Lines: lines, TotalLines: 1001})
	checkPage(t, c, 0, nil, Page{Lines: lines[:1000], TotalLines: 1001, Remaining: 1})
	checkPage(t, c, 0, new(math.MaxInt), Page{Lines: lines[1000:], ReadFrom: 1000, TotalLines: 1001})
}
