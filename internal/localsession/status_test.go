package localsession_test

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

func checkStatus(t *testing.T, o *localsession.Owner, h localsession.Handle, want localsession.Status) {
	t.Helper()
	s, err := o.Status(h)
	if err != nil || s != want {
		t.Fatalf("status %+v, %v, want %+v", s, err, want)
	}
	active, err := o.Active()
	got, listed := active[h]
	if err != nil || listed != (s.Phase == localsession.Attached || s.Phase == localsession.Stopping) || listed && got != s {
		t.Fatalf("active %+v, %v, status %+v", active, err, s)
	}
}

func TestStatusAndLateReap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := localsession.New()
		h, err := o.Reserve()
		if err != nil {
			t.Fatal(err)
		}
		checkStatus(t, o, h, localsession.Status{Phase: localsession.Reserved})
		if _, err := o.Cursor(h); err != localsession.ErrState {
			t.Fatal(err)
		}
		if result, err := o.Stop(t.Context(), h, context.Canceled); err != nil || result != (localsession.Result{Cause: context.Canceled}) {
			t.Fatal(result, err)
		}
		checkStatus(t, o, h, localsession.Status{Phase: localsession.Finished})
		p, other := attach(t, o), attach(t, o)
		active, err := o.Active()
		if err != nil || len(active) != 2 {
			t.Fatal(active, err)
		}
		clear(active)
		wait, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := o.Wait(wait, p.h); err != context.DeadlineExceeded || p.life.closes.Load() != 0 {
			t.Fatal("observation changed the session", err)
		}
		checkStatus(t, o, p.h, localsession.Status{Phase: localsession.Attached, Elapsed: time.Second})
		if _, err := o.Stop(wait, p.h, context.DeadlineExceeded); err != context.DeadlineExceeded {
			t.Fatal(err)
		}
		<-p.life.called
		checkStatus(t, o, p.h, localsession.Status{Phase: localsession.Stopping, Elapsed: time.Second})
		if err := o.Reaped(p.h, localsession.Exit{Stopped: true, Code: 23}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
		checkStatus(t, o, p.h, localsession.Status{Phase: localsession.Draining, Elapsed: time.Second})
		active, err = o.Active()
		if err != nil || len(active) != 1 || active[other.h].Phase != localsession.Attached {
			t.Fatal("unrelated handle lost", active, err)
		}
		p.write.Close()
		want := localsession.Result{Reaped: true, CodeKnown: true, Code: 23, Cause: context.DeadlineExceeded}
		if result, err := o.Wait(t.Context(), p.h); err != nil || result != want {
			t.Fatal(result, err)
		}
		checkStatus(t, o, p.h, localsession.Status{Phase: localsession.Finished, Elapsed: time.Second})
		p.checkClosed(t)
		other.write.Close()
		if err := o.Reaped(other.h, localsession.Exit{}); err != nil {
			t.Fatal(err)
		}
		if err := o.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := o.Active(); err != outputlog.ErrClosed {
			t.Fatal(err)
		}
		if _, err := o.Status(p.h); err != outputlog.ErrClosed {
			t.Fatal(err)
		}
		if result, err := o.Wait(t.Context(), p.h); err != nil || result != want {
			t.Fatal(result, err)
		}
		other.checkClosed(t)
	})
}

func TestSingleStreamHints(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := localsession.New()
		p := attach(t, o)
		for i, sample := range []struct{ text, hint string }{
			{"       ", ""}, {"\ncollecting ... ", ""}, {"\n| a | b | ", ""},
			{"\nerror, retrying\n>", ""}, {">> ", ">>> "}, {"... ", "... "},
			{"\n> | ", "| "}, {"\nanswer>>> ", ">>> "}, {"\nnormal output\n", ""},
			{"\nPS Z:\\> ", "> "}, {"\nZ:\\>", "> "}, {"\n+ ", "+ "},
			{"\n" + strings.Repeat("星", 65535) + "🙂" + strings.Repeat("> ", 2048), "> "},
			{"\n>>> \n", ""}, {"\n>>> ", ">>> "},
		} {
			if _, err := io.WriteString(p.write, sample.text); err != nil {
				t.Fatalf("chunk %d: %v", i, err)
			}
			synctest.Wait()
			checkStatus(t, o, p.h, localsession.Status{Phase: localsession.Attached, Prompt: sample.hint})
		}
		// No state observation consumes text. Reaping clears the hint even
		// before EOF. The original text remains available to the cursor.
		if err := o.Reaped(p.h, localsession.Exit{}); err != nil {
			t.Fatal(err)
		}
		checkStatus(t, o, p.h, localsession.Status{Phase: localsession.Draining})
		p.write.Close()
		if result, err := o.Wait(t.Context(), p.h); err != nil || !result.CodeKnown || result.Cause != nil {
			t.Fatal(result, err)
		}
		first, err := p.c.Read(0, new(1))
		if err != nil || !slices.Equal(first.Lines, []string{"       "}) {
			t.Fatal(first, err)
		}
		last, err := p.c.Read(-1, nil)
		if err != nil || !slices.Equal(last.Lines, []string{">>> "}) || last.Exit == nil {
			t.Fatal(last, err)
		}
		if err := o.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		p.checkClosed(t)
	})
}

func TestBoundedWaitAndReadRevocation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := localsession.New()
		p := attach(t, o)
		start := time.Now()
		if result, err := o.Wait(t.Context(), p.h); err != context.DeadlineExceeded ||
			result.Reaped || time.Since(start) != 50*time.Second || p.life.closes.Load() != 0 {
			t.Fatal("observation deadline", result, err, time.Since(start))
		}
		waiter := make(chan error, 1)
		go func() {
			_, err := p.c.ReadNext(t.Context(), nil)
			waiter <- err
		}()
		synctest.Wait()
		closing := make(chan error, 1)
		go func() { closing <- o.Close(t.Context()) }()
		if err := <-waiter; err != outputlog.ErrClosed {
			t.Fatal(err)
		}
		<-p.life.called
		p.write.Close()
		if err := o.Reaped(p.h, localsession.Exit{Stopped: true, Code: 23}); err != nil {
			t.Fatal(err)
		}
		if err := <-closing; err != nil {
			t.Fatal(err)
		}
		p.checkClosed(t)
	})
}
