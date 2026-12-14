package localsession_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

func TestCompetingTransfers(t *testing.T) {
	o := localsession.New()
	h, err := o.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	var candidates [2]pair
	var results [2]error
	var g sync.WaitGroup
	start := make(chan struct{})
	for i := range candidates {
		r, w := io.Pipe()
		candidates[i] = pair{h: h, src: &stream{PipeReader: r}, write: w, life: &lifetime{called: make(chan struct{})}}
		g.Go(func() {
			<-start
			results[i] = o.Attach(h, candidates[i].src, candidates[i].life)
		})
	}
	close(start)
	g.Wait()
	winner := 0
	if results[0] != nil {
		winner = 1
	}
	if results[winner] != nil || results[1-winner] != localsession.ErrState {
		t.Fatal(results)
	}
	first, next := candidates[winner], candidates[1-winner]
	first.write.Close()
	if err := o.Reaped(h, localsession.Exit{Code: 7}); err != nil {
		t.Fatal(err)
	}
	result, err := o.Wait(t.Context(), h)
	if err != nil || result.Code != 7 {
		t.Fatal(result, err)
	}
	first.checkClosed(t)
	if next.life.closes.Load() != 0 || next.src.closes.Load() != 0 {
		t.Fatal("rejected handles were released")
	}
	// Only the rejected pair is still owned by the test. Hand it off using
	// a new reservation and exercise stale calls against the old one.
	next.h, err = o.Reserve()
	if err != nil || next.h == h {
		t.Fatal(next.h, err)
	}
	if err := o.Attach(next.h, next.src, next.life); err != nil {
		t.Fatal(err)
	}
	if old, err := o.Stop(t.Context(), h, context.Canceled); err != nil || old != result {
		t.Fatal(old, err)
	}
	if err := o.Reaped(h, localsession.Exit{}); err != localsession.ErrState || next.life.closes.Load() != 0 {
		t.Fatal("stale report affected replacement", err)
	}
	if _, err := io.WriteString(next.write, "second\n"); err != nil {
		t.Fatal(err)
	}
	next.write.Close()
	if err := o.Reaped(next.h, localsession.Exit{}); err != nil {
		t.Fatal(err)
	}
	if r, err := o.Wait(t.Context(), next.h); err != nil || !r.CodeKnown || r.Code != 0 || r.Cause != nil {
		t.Fatal(r, err)
	}
	for _, p := range []pair{first, next} {
		c, err := o.Cursor(p.h)
		if err != nil {
			t.Fatal(err)
		}
		page, err := c.Read(0, nil)
		if err != nil || page.Exit == nil || p.h == h && (len(page.Lines) != 0 || page.Exit.Code != 7) ||
			p.h != h && (!slices.Equal(page.Lines, []string{"second"}) || page.Exit.Code != 0) {
			t.Fatal("mixed generations", page, err)
		}
		p.checkClosed(t)
	}
	if err := o.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

type delayedClose struct {
	*stream
	entered, release chan struct{}
	failure          error
}

func (s *delayedClose) Close() error {
	err := s.stream.Close()
	close(s.entered)
	<-s.release
	return errors.Join(err, s.failure)
}

func TestReapedWhileOutputClosePending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := localsession.New()
		h, err := o.Reserve()
		if err != nil {
			t.Fatal(err)
		}
		r, w := io.Pipe()
		src := &delayedClose{
			stream: &stream{PipeReader: r}, entered: make(chan struct{}),
			release: make(chan struct{}), failure: errors.New("late output release failure"),
		}
		life := &lifetime{called: make(chan struct{})}
		if err := o.Attach(h, src, life); err != nil {
			t.Fatal(err)
		}
		for range outputlog.MaxActiveRecords - 1 {
			if _, err := o.Reserve(); err != nil {
				t.Fatal(err)
			}
		}
		w.Close()
		<-src.entered
		if err := o.Reaped(h, localsession.Exit{Code: 7}); err != nil {
			t.Fatal(err)
		}
		if result, err := o.Stop(t.Context(), h, context.Canceled); err != context.DeadlineExceeded || result.Reaped {
			t.Fatal("cleanup reported too early", result, err)
		}
		checkStatus(t, o, h, localsession.Status{Phase: localsession.Draining})
		if _, err := o.Reserve(); err != outputlog.ErrCapacity {
			t.Fatal("slot released before output close", err)
		}
		close(src.release)
		for range 2 {
			result, err := o.Wait(t.Context(), h)
			if result != (localsession.Result{Code: 7, CodeKnown: true, Reaped: true}) || !errors.Is(err, src.failure) || errors.Is(err, localsession.ErrDrain) {
				t.Fatal(result, err)
			}
		}
		if src.closes.Load() != 1 || life.closes.Load() != 1 {
			t.Fatal("duplicated a close")
		}
		if _, err := o.Reserve(); err != nil {
			t.Fatal(err)
		}
		if err := o.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}
