package localsession_test

import (
	"context"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

func TestConcurrentOwnersAndCursors(t *testing.T) {
	owners := [2]*localsession.Owner{localsession.New(), localsession.New()}
	pairs := [2]pair{attach(t, owners[0]), attach(t, owners[1])}
	names := [2]string{"南", "北"}
	start := make(chan struct{})
	var g sync.WaitGroup
	for i, o := range owners {
		p, foreign, name := pairs[i], pairs[1-i], names[i]
		second, err := o.Cursor(p.h)
		if err != nil {
			t.Fatal(err)
		}
		g.Go(func() {
			<-start
			if _, err := io.WriteString(p.write, name+"1\n"+name+"2\n"+name+"3\n"); err != nil {
				t.Error(err)
			}
			p.write.Close()
			if err := o.Reaped(p.h, localsession.Exit{Code: i}); err != nil {
				t.Error(err)
			}
		})
		g.Go(func() {
			<-start
			for range 16 {
				if _, err := o.Status(foreign.h); err != localsession.ErrHandle {
					t.Error("foreign status", err)
				}
				if _, err := o.Cursor(foreign.h); err != localsession.ErrHandle {
					t.Error("foreign cursor", err)
				}
				if _, err := o.Stop(t.Context(), foreign.h, context.Canceled); err != localsession.ErrHandle {
					t.Error("foreign stop", err)
				}
				active, err := o.Active()
				if _, found := active[foreign.h]; found || err != nil || len(active) > 1 {
					t.Errorf("unexpected handles %+v, %v", active, err)
				}
			}
		})
		for _, c := range []*outputlog.Cursor{p.c, second} {
			g.Go(func() {
				<-start
				page, err := c.ReadNext(t.Context(), new(1))
				if err != nil || !slices.Equal(page.Lines, []string{name + "1"}) {
					t.Errorf("first %+v, %v", page, err)
				}
				if r, err := o.Wait(t.Context(), p.h); err != nil || r != (localsession.Result{Reaped: true, CodeKnown: true, Code: i}) {
					t.Errorf("reaped %+v, %v", r, err)
				}
				for _, step := range []struct {
					offset, index, remaining int
					line                     string
				}{
					{-1, 2, 0, name + "3"}, {1, 1, 1, name + "2"}, {0, 1, 1, name + "2"}, {0, 2, 0, name + "3"},
				} {
					page, err = c.Read(step.offset, new(1))
					if err != nil || page.ReadFrom != step.index || page.Remaining != step.remaining ||
						page.Exit == nil || page.Exit.Code != i || !slices.Equal(page.Lines, []string{step.line}) {
						t.Errorf("step %+v: page %+v, %v", step, page, err)
					}
				}
			})
		}
	}
	close(start)
	g.Wait()
	if err := owners[0].Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := pairs[0].c.Read(0, nil); err != outputlog.ErrClosed {
		t.Fatal(err)
	}
	if page, err := pairs[1].c.Read(-1, nil); err != nil || !slices.Equal(page.Lines, []string{"北3"}) {
		t.Fatal("closing one owner affected another", page, err)
	}
	if err := owners[1].Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, p := range pairs {
		p.checkClosed(t)
	}
}

func TestCloseStopReapRace(t *testing.T) {
	o := localsession.New()
	p := attach(t, o)
	p.write.Close()
	var g sync.WaitGroup
	var reports atomic.Int32
	start := make(chan struct{})
	want := localsession.Result{Reaped: true, CodeKnown: true, Code: 23}
	for range 4 {
		g.Go(func() {
			<-start
			if err := o.Close(t.Context()); err != nil {
				t.Error(err)
			}
		})
		g.Go(func() {
			<-start
			if r, err := o.Stop(t.Context(), p.h, context.Canceled); err != nil || r != want {
				t.Error(r, err)
			}
		})
		g.Go(func() {
			<-start
			switch err := o.Reaped(p.h, localsession.Exit{Code: 23}); err {
			case nil:
				reports.Add(1)
			case localsession.ErrState:
			default:
				t.Error(err)
			}
		})
	}
	close(start)
	g.Wait()
	if r, err := o.Wait(t.Context(), p.h); err != nil || r != want || reports.Load() != 1 {
		t.Fatal(r, err, reports.Load())
	}
	if _, err := p.c.Read(0, nil); err != outputlog.ErrClosed {
		t.Fatal(err)
	}
	p.checkClosed(t)
}
