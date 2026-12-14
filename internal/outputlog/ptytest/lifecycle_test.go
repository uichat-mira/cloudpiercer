//go:build rel019fixture && (linux || darwin)

package ptytest

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

func newRecords(t *testing.T) *localsession.Owner {
	t.Helper()
	records := localsession.New()
	t.Cleanup(func() {
		if err := records.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return records
}

func ready(t *testing.T, records *localsession.Owner) (*peer, *outputlog.Cursor) {
	t.Helper()
	p, err := startPeer(t, records)
	if err != nil {
		t.Fatal(err)
	}
	cursor := p.cursor(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	page, err := cursor.ReadNext(ctx, nil)
	if err != nil || page.Exit != nil || !slices.Equal(page.Lines, []string{readyLine}) || page.TotalLines != 1 {
		t.Fatalf("awaiting peer: %+v, %v", page, err)
	}
	if s, err := records.Status(p.handle); err != nil || s.Phase != localsession.Attached || s.Elapsed < 0 || s.Prompt != "" {
		t.Fatalf("attached PTY: %+v, %v", s, err)
	}
	t.Logf("PTY %dx%d confirmed on stdin/stdout/stderr, kernel echo disabled, child ready", rows, cols)
	return p, cursor
}

func completedPage(t *testing.T, c *outputlog.Cursor, offset int, length *int, code, total, from, remaining int, want ...string) {
	t.Helper()
	page, err := c.Read(offset, length)
	if err != nil || page.Exit == nil || page.Exit.Code != code || page.Exit.RuntimeMS < 0 ||
		page.ReadFrom != from || page.TotalLines != total || page.Remaining != remaining ||
		page.EvictedLines != 0 || !slices.Equal(page.Lines, want) {
		t.Fatalf("page at offset %d: %+v, exit %+v, error %v, want %q", offset, page, page.Exit, err, want)
	}
}

func checkFinished(t *testing.T, p *peer, code int) {
	t.Helper()
	result, err := p.owner.Wait(t.Context(), p.handle)
	if err != nil || !result.Reaped || !result.CodeKnown || result.Code != code {
		t.Fatalf("peer exit %d, want %d: %v", result.Code, code, err)
	}
	if s, err := p.owner.Status(p.handle); err != nil || s.Phase != localsession.Finished || s.Prompt != "" {
		t.Fatalf("finished PTY: %+v, %v", s, err)
	}
	if active, err := p.owner.Active(); err != nil || active[p.handle].Phase != 0 {
		t.Fatalf("reaped PTY still present: %v, %v", active, err)
	}
	if _, err := p.master.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("PTY master still accessible: %v", err)
	}
	// The marker is emitted only after a real Wait on the peer's sole child.
	total := 2
	if code == 0 {
		total = 5
	}
	completedPage(t, p.cursor(t), -1, nil, code, total, total-1, 0, reapedLine)
	t.Logf("child Wait succeeded, peer exit %d, lifecycle cause %v, PTY closed", result.Code, result.Cause)
}

func TestPTYNaturalExitAndPagination(t *testing.T) {
	p, c := ready(t, newRecords(t))
	// A read deadline must neither consume a line nor cancel the peer.
	wait, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	_, err := c.ReadNext(wait, nil)
	cancel()
	if err != context.DeadlineExceeded {
		t.Fatalf("idle read: %v", err)
	}
	if err := p.sendSample(); err != nil {
		t.Fatal(err)
	}
	if err := p.finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkFinished(t, p, 0)
	echo := "echo " + strings.TrimSuffix(sample, "\n")
	completedPage(t, c, 0, new(2), 0, 5, 1, 2, echo, "line one")
	completedPage(t, c, -2, new(1), 0, 5, 3, 1, "line two")
	completedPage(t, c, 1, new(1), 0, 5, 1, 3, echo)
	completedPage(t, c, 0, nil, 0, 5, 3, 0, "line two", reapedLine)
	completedPage(t, c, 0, nil, 0, 5, 5, 0)
	completedPage(t, p.cursor(t), 0, nil, 0, 5, 0, 0, readyLine, echo, "line one", "line two", reapedLine)
	t.Log("read deadline preserved the peer, UTF-8 round trip and five-line continuation/absolute/tail counts passed")
}

func TestPTYLifetimeStop(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			p, cursor := ready(t, newRecords(t))
			var ctx context.Context
			if cause == context.Canceled {
				canceled, cancel := context.WithCancel(t.Context())
				cancel()
				ctx = canceled
			} else {
				deadline, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
				defer cancel()
				ctx = deadline
			}
			if err := p.finish(ctx); err != cause {
				t.Fatalf("got %v, want %v", err, cause)
			}
			checkFinished(t, p, canceledExit)
			completedPage(t, cursor, 0, nil, canceledExit, 2, 1, 0, reapedLine)
			completedPage(t, cursor, 0, nil, canceledExit, 2, 2, 0)
		})
	}
}

func TestPTYOwnerReturnsEarly(t *testing.T) {
	records := newRecords(t)
	var p *peer
	var cursor *outputlog.Cursor
	if !t.Run("owner", func(t *testing.T) {
		p, cursor = ready(t, records)
		// No input or explicit finish. The owner's cleanup must join both
		// processes and the reader before returning to the enclosing test.
	}) {
		return
	}
	select {
	case <-p.reported:
	default:
		t.Fatal("owner returned with unfinished work")
	}
	result, err := p.owner.Wait(t.Context(), p.handle)
	if err != nil || result.Cause != context.Canceled {
		t.Fatalf("owner release: %+v, %v", result, err)
	}
	checkFinished(t, p, canceledExit)
	completedPage(t, cursor, 0, nil, canceledExit, 2, 1, 0, reapedLine)
}

func TestPTYConcurrentCapacityAndReap(t *testing.T) {
	records := newRecords(t)
	stopped, stoppedCursor := ready(t, records)
	natural, naturalCursor := ready(t, records)
	// Fill the other slots in memory. Rejection happens before PTY setup.
	for range outputlog.MaxActiveRecords - 2 {
		if _, err := records.Reserve(); err != nil {
			t.Fatal(err)
		}
	}
	full := func() {
		t.Helper()
		if p, err := startPeer(t, records); err != outputlog.ErrCapacity || p != nil {
			t.Fatalf("admission when full: %p, %v", p, err)
		}
	}
	full()
	active, err := records.Active()
	if err != nil || len(active) != 2 || active[stopped.handle].Phase != localsession.Attached || active[natural.handle].Phase != localsession.Attached {
		t.Fatalf("expected two attached handles and no reservations: %v, %v", active, err)
	}
	stop, cancel := context.WithCancel(t.Context())
	cancel()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := stopped.finish(stop); err != context.Canceled {
				t.Errorf("stop: %v", err)
			}
		})
	}
	if err := natural.sendSample(); err != nil {
		t.Error(err)
	}
	if err := natural.finish(t.Context()); err != nil {
		t.Error(err)
	}
	wg.Wait()
	checkFinished(t, stopped, canceledExit)
	checkFinished(t, natural, 0)
	completedPage(t, stoppedCursor, 0, nil, canceledExit, 2, 1, 0, reapedLine)
	completedPage(t, naturalCursor, 0, nil, 0, 5, 1, 0, "echo 晨光 42", "line one", "line two", reapedLine)
	for range 2 {
		if _, err := records.Reserve(); err != nil {
			t.Fatalf("active slot not returned: %v", err)
		}
	}
	full()
	if err := records.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, cursor := range []*outputlog.Cursor{stoppedCursor, naturalCursor} {
		if _, err := cursor.Read(0, nil); err != outputlog.ErrClosed {
			t.Fatalf("cursor after close: %v", err)
		}
	}
	t.Log("two concurrent PTYs, four stop requests, exactly two slots returned, old cursors closed")
}
