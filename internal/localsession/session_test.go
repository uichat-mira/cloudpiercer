package localsession_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

type stream struct {
	*io.PipeReader
	closes atomic.Int32
}

func (s *stream) Close() error {
	s.closes.Add(1)
	return s.PipeReader.Close()
}

type lifetime struct {
	called chan struct{}
	closes atomic.Int32
	block  chan struct{}
	err    error
}

func (l *lifetime) Close() error {
	if l.closes.Add(1) == 1 {
		close(l.called)
	}
	if l.block != nil {
		<-l.block
	}
	return l.err
}

type pair struct {
	h     localsession.Handle
	c     *outputlog.Cursor
	src   *stream
	write *io.PipeWriter
	life  *lifetime
}

func attach(t *testing.T, o *localsession.Owner) pair {
	t.Helper()
	h, err := o.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	r, w := io.Pipe()
	src := &stream{PipeReader: r}
	l := &lifetime{called: make(chan struct{})}
	if err = o.Attach(h, src, l); err != nil {
		t.Fatal(err)
	}
	c, err := o.Cursor(h)
	if err != nil {
		t.Fatal(err)
	}
	return pair{h, c, src, w, l}
}

func (p pair) checkClosed(t *testing.T) {
	t.Helper()
	if p.src.closes.Load() != 1 || p.life.closes.Load() != 1 {
		t.Fatalf("closes: output %d, lifetime %d", p.src.closes.Load(), p.life.closes.Load())
	}
}

func TestOwnerIsolationAndTransfer(t *testing.T) {
	o, other := localsession.New(), localsession.New()
	p := attach(t, o)
	spare, err := o.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	unowned := &lifetime{called: make(chan struct{})}
	copyOwner := *o
	for _, foreign := range []*localsession.Owner{other, &copyOwner, {}, nil} {
		if _, err := foreign.Status(p.h); err != localsession.ErrHandle {
			t.Fatal(err)
		}
		if foreign != other {
			if _, err := foreign.Active(); err != localsession.ErrHandle {
				t.Fatal(err)
			}
		}
		if _, err := foreign.Cursor(p.h); err != localsession.ErrHandle {
			t.Fatal(err)
		}
		if _, err := foreign.Wait(t.Context(), p.h); err != localsession.ErrHandle {
			t.Fatal(err)
		}
		if _, err := foreign.Stop(t.Context(), p.h, context.Canceled); err != localsession.ErrHandle {
			t.Fatal(err)
		}
		if foreign.Reaped(p.h, localsession.Exit{}) != localsession.ErrHandle || foreign.Attach(p.h, r, unowned) != localsession.ErrHandle {
			t.Fatal("foreign mutation accepted")
		}
	}
	var nilStream *stream
	if o.Attach(spare, nilStream, unowned) != localsession.ErrState ||
		o.Attach(spare, p.src, unowned) != localsession.ErrState ||
		o.Attach(spare, r, p.life) != localsession.ErrState ||
		o.Attach(spare, r, r) != localsession.ErrState ||
		o.Attach(p.h, r, unowned) != localsession.ErrState {
		t.Fatal("invalid transfer accepted")
	}
	if err := other.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Stop(t.Context(), spare, context.Canceled); err != nil {
		t.Fatal(err)
	}
	if o.Attach(spare, r, unowned) != localsession.ErrState || unowned.closes.Load() != 0 || p.life.closes.Load() != 0 {
		t.Fatal("rejected transfer closed endpoints or reused stale reservation")
	}
	if err := o.Reaped(p.h, localsession.Exit{Code: 7}); err != nil {
		t.Fatal(err)
	}
	// The final fragments may arrive after Wait. Split a UTF-8 code point.
	for _, b := range []byte("尾声\n") {
		if _, err := p.write.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	p.write.Close()
	result, err := o.Wait(t.Context(), p.h)
	if err != nil || !result.Reaped || result.Code != 7 || result.Cause != nil {
		t.Fatalf("result %+v, %v", result, err)
	}
	page, err := p.c.Read(0, nil)
	if err != nil || page.Exit == nil || page.Exit.Code != 7 || !slices.Equal(page.Lines, []string{"尾声"}) {
		t.Fatalf("%+v %v", page, err)
	}
	p.checkClosed(t)
	if err := o.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.c.Read(0, nil); err != outputlog.ErrClosed {
		t.Fatal(err)
	}
}

func TestNaturalExitWinsStopRace(t *testing.T) {
	o := localsession.New()
	p := attach(t, o)
	p.write.Close()
	var group sync.WaitGroup
	start := make(chan struct{})
	for range 8 {
		group.Go(func() {
			<-start
			result, err := o.Stop(t.Context(), p.h, context.Canceled)
			if err != nil || !result.Reaped || result.Cause != nil || result.Code != 23 {
				t.Errorf("late stop replaced natural result %+v, %v", result, err)
			}
		})
	}
	close(start)
	// Same numeric code as the fixed fixture's cancellation, no acknowledgement.
	if err := o.Reaped(p.h, localsession.Exit{Code: 23}); err != nil {
		t.Fatal(err)
	}
	group.Wait()
	if err := o.Reaped(p.h, localsession.Exit{Stopped: true}); err != localsession.ErrState {
		t.Fatal(err)
	}
	p.checkClosed(t)
	if err := o.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestStopDeadlineKeepsSlotUntilReaped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := localsession.New()
		p := attach(t, o)
		p.write.Close()
		for range 12 {
			if _, err := o.Reserve(); err != nil {
				t.Fatal(err)
			}
		}
		start := time.Now()
		result, err := o.Stop(t.Context(), p.h, context.DeadlineExceeded)
		if err != context.DeadlineExceeded || result.Reaped || time.Since(start) != localsession.ShutdownLimit {
			t.Fatalf("premature success %+v, %v after %v", result, err, time.Since(start))
		}
		if _, err := o.Reserve(); err != nil {
			t.Fatal(err)
		}
		active, err := o.Active()
		if err != nil || active[p.h].Phase != localsession.Stopping {
			t.Fatal("lost pending session", active, err)
		}
		if err := o.Reaped(p.h, localsession.Exit{Code: 23, Stopped: true}); err != nil {
			t.Fatal(err)
		}
		result, err = o.Stop(t.Context(), p.h, context.Canceled)
		if err != nil || !result.Reaped || result.Cause != context.DeadlineExceeded || result.Code != 23 {
			t.Fatalf("reconciliation %+v, %v", result, err)
		}
		p.checkClosed(t)
		if _, err := o.Reserve(); err != nil {
			t.Fatal(err)
		}
		if err := o.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestOwnerCloseDeadlineAndLateFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := localsession.New()
		a, b := attach(t, o), attach(t, o)
		closeFailure := errors.New("synthetic lifetime failure")
		a.life.err = closeFailure
		a.life.block = make(chan struct{})
		b.write.Close()
		start := time.Now()
		if err := o.Close(t.Context()); err != context.DeadlineExceeded || time.Since(start) != localsession.ShutdownLimit {
			t.Fatalf("shared deadline: %v after %s", err, time.Since(start))
		}
		if _, err := o.Reserve(); err != outputlog.ErrClosed {
			t.Fatal(err)
		}
		if _, err := a.c.Read(0, nil); err != outputlog.ErrClosed {
			t.Fatal(err)
		}
		for _, p := range []pair{a, b} {
			p.checkClosed(t)
			if err := o.Reaped(p.h, localsession.Exit{Code: 23, Stopped: true}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := o.Wait(t.Context(), b.h); err != nil {
			t.Fatal(err)
		}
		close(a.life.block)
		for range 2 {
			if err := o.Close(t.Context()); !errors.Is(err, closeFailure) || !errors.Is(err, localsession.ErrDrain) {
				t.Fatalf("lost release error: %v", err)
			}
		}
		a.checkClosed(t)
		b.checkClosed(t)
		a.write.Close()
	})
}

func TestOutputFailureAndMissingStatus(t *testing.T) {
	o := localsession.New()
	p := attach(t, o)
	if _, err := p.write.Write([]byte{0xe5}); err != nil {
		t.Fatal(err)
	}
	p.write.Close()
	<-p.life.called
	failure := errors.New("exit status unavailable")
	if err := o.Reaped(p.h, localsession.Exit{Err: failure}); err != nil {
		t.Fatal(err)
	}
	result, err := o.Wait(t.Context(), p.h)
	if !result.Reaped || result.CodeKnown || !errors.Is(err, failure) || !errors.Is(err, outputlog.ErrInvalidText) {
		t.Fatalf("result %+v, %v", result, err)
	}
	if _, err := p.c.Read(0, nil); err != outputlog.ErrClosed {
		t.Fatal("fabricated successful exit", err)
	}
	p.checkClosed(t)
	if err := o.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}
