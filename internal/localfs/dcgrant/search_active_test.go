//go:build linux || darwin || windows

package dcgrant_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

func activeGrant(t *testing.T) (*dcgrant.Grant, string) {
	t.Helper()
	g, root := directoryGrant(t, searchTools...)
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("before\nhit\nafter\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return g, root
}

func checkGone(t *testing.T, g *dcgrant.Grant, id string) {
	t.Helper()
	if _, err := g.GetMoreSearchResults(t.Context(), id, 0, nil); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read after removal: %v", err)
	}
	if ids, err := g.ListSearches(t.Context()); err != nil || slices.Contains(ids, id) {
		t.Fatalf("list after removal: %q, %v", ids, err)
	}
}

func TestSearchActiveBegin(t *testing.T) {
	g, root := activeGrant(t)
	ctx := t.Context()
	window := 1
	run, err := g.BeginTextSearch(ctx, root, localfs.TextQuery{Pattern: "hit", ContextLines: &window})
	if err != nil || run.ID == "" {
		t.Fatalf("begin: %q %v", run.ID, err)
	}
	window = 0 // The worker must own its options before Begin returns.
	if err := run.Wait(); err != nil {
		t.Fatal(err)
	}
	page, err := g.GetMoreSearchResults(ctx, run.ID, 0, nil)
	if err != nil || !page.IsComplete || page.TotalMatches != 1 || page.TotalResults != 3 {
		t.Fatalf("completed: %+v %v", page, err)
	}
	if err := g.StopSearch(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	checkGone(t, g, run.ID)
	if err := run.Wait(); err != nil {
		t.Fatalf("completion changed after release: %v", err)
	}

	if r, err := g.BeginFileSearch(ctx, filepath.Dir(root), localfs.FileQuery{Pattern: "*.txt"}); !errors.Is(err, fs.ErrPermission) || r.ID != "" {
		t.Fatalf("outside root: %q %v", r.ID, err)
	}
	if r, err := g.BeginTextSearch(ctx, ".", localfs.TextQuery{}); !errors.Is(err, fs.ErrInvalid) || r.ID != "" {
		t.Fatalf("invalid query: %q %v", r.ID, err)
	}
	if err := os.WriteFile(filepath.Join(root, "bad.txt"), []byte(strings.Repeat("hit\n", 1025)), 0600); err != nil {
		t.Fatal(err)
	}
	failed, err := g.BeginTextSearch(ctx, ".", localfs.TextQuery{Pattern: "hit"})
	if err != nil || !errors.Is(failed.Wait(), localfs.ErrSearchLimit) {
		t.Fatalf("scan failure: begin=%v wait=%v", err, failed.Wait())
	}
	checkGone(t, g, failed.ID)
}

func TestSearchActiveStopAndIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		f := newGrantFixture(t)
		f.cfg.Tools = searchTools
		root := filepath.Join(f.base, "workspace")
		if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("hit"), 0600); err != nil {
			t.Fatal(err)
		}
		open := func() *dcgrant.Grant {
			g, err := f.prepare(t, root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { g.Close() })
			return g
		}
		owner, other := open(), open()
		first, canceled, release := owner.HoldTextScan(t, ctx, root)
		second, secondCanceled, releaseSecond := owner.HoldTextScan(t, ctx, root)
		if ids, err := owner.ListSearches(ctx); err != nil || len(ids) != 2 ||
			!slices.Contains(ids, first.ID) || !slices.Contains(ids, second.ID) {
			t.Fatalf("running IDs: %q %v", ids, err)
		}
		for _, offset := range []int{0, -1} {
			p, err := owner.GetMoreSearchResults(ctx, first.ID, offset, nil)
			if err != nil || p.IsComplete || p.HasMoreResults != (offset >= 0) ||
				p.TotalMatches != 0 || p.TotalResults != 0 || p.ReturnedCount != 0 || len(p.Rows) != 0 {
				t.Fatalf("running page: %+v %v", p, err)
			}
		}
		checkGone(t, other, first.ID)
		if err := other.StopSearch(ctx, first.ID); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("foreign stop: %v", err)
		}
		select {
		case <-canceled:
			t.Fatal("foreign grant interrupted the scan")
		default:
		}
		stopped := make(chan error, 1)
		go func() { stopped <- owner.StopSearch(ctx, first.ID) }()
		synctest.Wait()
		select {
		case <-canceled:
		default:
			t.Fatal("stop did not signal the worker")
		}
		select {
		case <-secondCanceled:
			t.Fatal("stop affected sibling scan")
		case err := <-stopped:
			t.Fatalf("stop returned before worker cleanup: %v", err)
		default:
		}
		release()
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
		if err := first.Wait(); !errors.Is(err, context.Canceled) {
			t.Fatalf("stopped: %v", err)
		}
		checkGone(t, owner, first.ID)
		releaseSecond()
		if err := second.Wait(); err != nil {
			t.Fatal(err)
		}
		if p, err := owner.GetMoreSearchResults(ctx, second.ID, 0, nil); err != nil || !p.IsComplete || p.TotalMatches != 1 {
			t.Fatalf("sibling: %+v %v", p, err)
		}
	})
}

func TestSearchActiveNoImplicitDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, root := activeGrant(t)
		run, canceled, release := g.HoldTextScan(t, t.Context(), root)
		time.Sleep(10 * time.Second)
		synctest.Wait()
		select {
		case <-canceled:
			t.Fatal("ordinary search was canceled by a hidden local deadline")
		default:
		}
		page, err := g.GetMoreSearchResults(t.Context(), run.ID, 0, nil)
		if err != nil || page.IsComplete {
			t.Fatal(page, err)
		}
		release()
		if err := run.Wait(); err != nil {
			t.Fatal(err)
		}
		page, err = g.GetMoreSearchResults(t.Context(), run.ID, 0, nil)
		if err != nil || !page.IsComplete || page.TotalMatches != 1 || page.TotalResults != 3 {
			t.Fatal(page, err)
		}
	})
}

func TestSearchActiveDeadlines(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delay time.Duration
	}{
		{"earlier caller", time.Second}, {"caller cancel", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g, root := activeGrant(t)
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				if tc.delay == time.Second {
					var earlier context.CancelFunc
					ctx, earlier = context.WithTimeout(ctx, tc.delay)
					defer earlier()
				}
				run, canceled, release := g.HoldTextScan(t, ctx, root)
				want := context.DeadlineExceeded
				if tc.delay == 0 {
					cancel()
					want = context.Canceled
				} else {
					time.Sleep(tc.delay - time.Nanosecond)
					select {
					case <-canceled:
						t.Fatal("early timeout")
					default:
					}
					time.Sleep(time.Nanosecond)
				}
				synctest.Wait()
				select {
				case <-canceled:
				default:
					t.Fatal("scan context remained live")
				}
				release()
				if err := run.Wait(); !errors.Is(err, want) {
					t.Fatalf("wait: got %v want %v", err, want)
				}
				checkGone(t, g, run.ID)
				for range 8 {
					if _, err := g.StartFileSearch(t.Context(), root, localfs.FileQuery{Pattern: "*.txt"}); err != nil {
						t.Fatalf("capacity not recovered: %v", err)
					}
				}
			})
		})
	}
}

func TestSearchActiveCloseAndCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, root := activeGrant(t)
		ctx := t.Context()
		// Completed and running sessions share one quota.
		if _, err := g.StartFileSearch(ctx, root, localfs.FileQuery{Pattern: "*.txt"}); err != nil {
			t.Fatal(err)
		}
		var runs [7]dcgrant.SearchRun
		var canceled [7]<-chan struct{}
		var release [7]func()
		for i := range runs {
			runs[i], canceled[i], release[i] = g.HoldTextScan(t, ctx, root)
		}
		checkFull := func() {
			t.Helper()
			if r, err := g.BeginFileSearch(ctx, root, localfs.FileQuery{Pattern: "*.txt"}); !errors.Is(err, localfs.ErrSearchLimit) || r.ID != "" {
				t.Fatalf("over capacity: %q %v", r.ID, err)
			}
		}
		checkFull()
		// The worker remains parked even after the stop caller gives up.
		stopCtx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if err := g.StopSearch(stopCtx, runs[0].ID); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stop deadline: %v", err)
		}
		checkFull()
		release[0]()
		if err := runs[0].Wait(); !errors.Is(err, context.Canceled) {
			t.Fatalf("worker outlived stop: %v", err)
		}
		checkGone(t, g, runs[0].ID)
		if _, err := g.StartFileSearch(ctx, root, localfs.FileQuery{Pattern: "*.txt"}); err != nil {
			t.Fatalf("slot not reclaimed: %v", err)
		}

		closed := make(chan error, 1)
		go func() { closed <- g.Close() }()
		synctest.Wait()
		for _, signal := range canceled[1:] {
			select {
			case <-signal:
			default:
				t.Fatal("close waited before canceling every scan")
			}
		}
		if r, err := g.BeginFileSearch(ctx, root, localfs.FileQuery{Pattern: "*.txt"}); !errors.Is(err, fs.ErrClosed) || r.ID != "" {
			t.Fatalf("start during close: %q %v", r.ID, err)
		}
		for i := 1; i < len(runs); i++ {
			synctest.Wait()
			select {
			case err := <-closed:
				t.Fatalf("close returned with scans outstanding: %v", err)
			default:
			}
			release[i]()
			if err := runs[i].Wait(); !errors.Is(err, fs.ErrClosed) {
				t.Fatalf("worker after close: %v", err)
			}
		}
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
		if _, err := g.ListSearches(ctx); !errors.Is(err, fs.ErrClosed) {
			t.Fatal(err)
		}
	})
}

func TestSearchActiveToolGrants(t *testing.T) {
	g, root := directoryGrant(t, "start_search")
	ctx := t.Context()
	run, canceled, release := g.HoldTextScan(t, ctx, root)
	if _, err := g.ListSearches(ctx); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := g.GetMoreSearchResults(ctx, run.ID, 0, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if err := g.StopSearch(ctx, run.ID); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	select {
	case <-canceled:
		t.Fatal("denied stop interrupted scan")
	default:
	}
	release()
	if err := run.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestSearchActiveStopRace(t *testing.T) {
	g, root := activeGrant(t)
	ctx := t.Context()
	// Both orderings are valid. The ID must be gone after Stop returns,
	// even when the scanner already had results ready to publish.
	completed, stopped := 0, 0
	for i := range 24 {
		var run dcgrant.SearchRun
		var err error
		if i%2 == 0 {
			run, err = g.BeginFileSearch(ctx, root, localfs.FileQuery{Pattern: "*.txt"})
		} else {
			run, err = g.BeginTextSearch(ctx, root, localfs.TextQuery{Pattern: "hit", ContextLines: new(0)})
		}
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- g.StopSearch(ctx, run.ID) }()
		page, err := g.GetMoreSearchResults(ctx, run.ID, 0, nil)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			t.Fatal(err)
		case page.IsComplete:
			if page.TotalMatches != 1 || page.ReturnedCount != 1 || len(page.Rows) != 1 || page.HasMoreResults {
				t.Fatalf("inconsistent snapshot: %+v", page)
			}
		default:
			if page.TotalResults != 0 || len(page.Rows) != 0 || !page.HasMoreResults {
				t.Fatalf("partial publication: %+v", page)
			}
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		switch err := run.Wait(); {
		case err == nil:
			completed++
		case errors.Is(err, context.Canceled):
			stopped++
		default:
			t.Fatal(err)
		}
		checkGone(t, g, run.ID)
	}
	t.Logf("completed before stop=%d, canceled before publication=%d", completed, stopped)
}

func TestSearchActivePublicationOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, root := activeGrant(t)
		ctx := t.Context()
		stop := func(run dcgrant.SearchRun) <-chan error {
			done := make(chan error, 1)
			go func() { done <- g.StopSearch(ctx, run.ID) }()
			synctest.Wait()
			return done
		}
		// Race both orders at the same point, with the complete rows in hand.
		published, commit := g.HoldReadyScan(t, ctx, root)
		commit()
		if err := <-stop(published); err != nil {
			t.Fatal(err)
		}
		if err := published.Wait(); err != nil {
			t.Fatalf("completion lost: %v", err)
		}
		checkGone(t, g, published.ID)

		canceled, publish := g.HoldReadyScan(t, ctx, root)
		done := stop(canceled)
		publish()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if err := canceled.Wait(); !errors.Is(err, context.Canceled) {
			t.Fatalf("stop lost: %v", err)
		}
		checkGone(t, g, canceled.ID)

		// A later shutdown must not rewrite an earlier stop or deadline.
		stopped, releaseStop := g.HoldReadyScan(t, ctx, root)
		earlier, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		expired, releaseTimeout := g.HoldReadyScan(t, earlier, root)
		stopping := stop(stopped)
		time.Sleep(time.Second)
		synctest.Wait()
		closed := make(chan error, 1)
		go func() { closed <- g.Close() }()
		synctest.Wait()
		releaseStop()
		releaseTimeout()
		if err := <-stopping; err != nil {
			t.Fatal(err)
		}
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
		if err := stopped.Wait(); !errors.Is(err, context.Canceled) {
			t.Errorf("stop changed to %v", err)
		}
		if err := expired.Wait(); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("timeout changed to %v", err)
		}
	})
}
