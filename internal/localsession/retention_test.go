package localsession_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

func TestSessionBoundsAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := localsession.New()
		live := attach(t, o)
		for _, sample := range []struct {
			text    string
			lines   int
			evicted uint64
		}{
			{strings.Repeat("\n", outputlog.MaxRetainedLines+3) + "end\n", outputlog.MaxRetainedLines, 4},
			// 17 forced-width lines plus the marker. With LF charged against
			// the byte budget only 15 full lines and the marker fit.
			{strings.Repeat("x", outputlog.MaxRetainedBytes+outputlog.MaxLineBytes) + "\nend\n", 16, 2},
		} {
			p := attach(t, o)
			if _, err := io.WriteString(p.write, sample.text); err != nil {
				t.Fatal(err)
			}
			p.write.Close()
			if err := o.Reaped(p.h, localsession.Exit{}); err != nil {
				t.Fatal(err)
			}
			if _, err := o.Wait(t.Context(), p.h); err != nil {
				t.Fatal(err)
			}
			p.checkClosed(t)
			time.Sleep(outputlog.ExitRetention - time.Nanosecond)
			page, err := p.c.Read(-1, nil)
			if err != nil || page.Exit == nil || page.EvictedLines != sample.evicted || page.TotalLines != sample.lines ||
				!slices.Equal(page.Lines, []string{"end"}) {
				t.Fatalf("retained %d lines, lost %d, error %v", page.TotalLines, page.EvictedLines, err)
			}
			time.Sleep(time.Nanosecond)
			if o.Prune() != 1 || o.Prune() != 0 {
				t.Fatal("expiry did not release exactly one record")
			}
			if _, err := p.c.Read(0, nil); err != outputlog.ErrClosed {
				t.Fatal("stale cursor", err)
			}
			if result, err := o.Wait(t.Context(), p.h); err != nil || !result.CodeKnown {
				t.Fatal("lost cleanup result", result, err)
			}
		}
		if _, err := io.WriteString(live.write, "still here\n"); err != nil {
			t.Fatal(err)
		}
		live.write.Close()
		if err := o.Reaped(live.h, localsession.Exit{}); err != nil {
			t.Fatal(err)
		}
		if page, err := live.c.ReadNext(t.Context(), nil); err != nil || !slices.Equal(page.Lines, []string{"still here"}) {
			t.Fatal(page, err)
		}
		if err := o.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		live.checkClosed(t)
	})
}

// Read may legally return (0, nil) or data and EOF together.
type intermittent struct{ reads, closes, empty int }

func (r *intermittent) Read(buf []byte) (int, error) {
	r.reads++
	if r.reads <= r.empty {
		return 0, nil
	}
	return copy(buf, "complete"), io.EOF
}
func (r *intermittent) Close() error { r.closes++; return nil }

func TestStreamProgressAndStopAcknowledgement(t *testing.T) {
	o := localsession.New()
	for _, n := range []int{1, 100} {
		h, err := o.Reserve()
		if err != nil {
			t.Fatal(err)
		}
		src := &intermittent{empty: n}
		life := &lifetime{called: make(chan struct{})}
		if err := o.Attach(h, src, life); err != nil {
			t.Fatal(err)
		}
		if n == 100 {
			<-life.called
		}
		// The short stream has no stop request, so a stop acknowledgement
		// is inconsistent. The stalled reader requests release itself.
		if err := o.Reaped(h, localsession.Exit{Stopped: true}); err != nil {
			t.Fatal(err)
		}
		r, err := o.Wait(t.Context(), h)
		if !r.Reaped || !r.CodeKnown || src.closes != 1 || life.closes.Load() != 1 {
			t.Fatal(r, err)
		}
		if n == 100 {
			if !errors.Is(err, io.ErrNoProgress) || r.Cause != io.ErrNoProgress || src.reads != 100 {
				t.Fatal(r, err, src.reads)
			}
			continue
		}
		if !errors.Is(err, localsession.ErrState) || r.Cause != nil || src.reads != 2 {
			t.Fatal(r, err, src.reads)
		}
		c, err := o.Cursor(h)
		if err != nil {
			t.Fatal(err)
		}
		if page, err := c.Read(0, nil); err != nil || page.Exit == nil || !slices.Equal(page.Lines, []string{"complete"}) {
			t.Fatal(page, err)
		}
	}
	if err := o.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}
