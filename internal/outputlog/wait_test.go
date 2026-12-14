package outputlog

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadNextTimeoutAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, c := timeline(t)
		for _, limit := range []time.Duration{25 * time.Millisecond, time.Hour} {
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			start := time.Now()
			_, err := c.ReadNext(ctx, nil)
			cancel()
			if err != context.DeadlineExceeded || time.Since(start) != min(limit, 50*time.Second) {
				t.Fatalf("wait with %s returned %v after %s", limit, err, time.Since(start))
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		result := make(chan error, 1)
		go func() {
			_, err := c.ReadNext(ctx, nil)
			result <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-result; err != context.Canceled {
			t.Fatal(err)
		}
		add(t, r, "unread\n")
		if _, err := c.ReadNext(ctx, nil); err != context.Canceled {
			t.Fatal(err)
		}
		checkPage(t, c, 0, nil, Page{Lines: []string{"unread"}, TotalLines: 1})
	})
}

func TestReadNextEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, a := timeline(t)
		b := r.Cursor()
		ctx := context.Background()
		if p, err := a.ReadNext(ctx, new(0)); err != nil || len(p.Lines) != 0 {
			t.Fatalf("zero length: %+v, %v", p, err)
		}
		if _, err := a.ReadNext(ctx, new(-1)); err != ErrInvalidLength {
			t.Fatal(err)
		}
		for _, step := range []struct{ append, want string }{{"one", "one"}, {" two", "one two"}, {"\n", "one two"}} {
			for _, cursor := range []*Cursor{a, b} {
				go func() {
					p, err := cursor.ReadNext(ctx, new(1))
					if err != nil || !slices.Equal(p.Lines, []string{step.want}) || p.Exit != nil {
						t.Errorf("unexpected wake: %+v, %v", p, err)
					}
				}()
			}
			synctest.Wait()
			add(t, r, step.append)
			synctest.Wait()
		}
		go func() {
			p, err := a.ReadNext(ctx, nil)
			if err != nil || p.Exit == nil || p.Exit.Code != 7 || len(p.Lines) != 0 {
				t.Errorf("exit: %+v, %v", p, err)
			}
		}()
		synctest.Wait()
		exitAt(t, r, 35, 7)
		synctest.Wait()
		add(t, r, "late\n")
		if p, err := a.ReadNext(ctx, nil); err != nil || !slices.Equal(p.Lines, []string{"late"}) || p.Exit == nil {
			t.Fatalf("late output: %+v, %v", p, err)
		}
	})
}

func TestReadNextSharedCursorAndClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _ := collectionAtEpoch(t)
		r := openRecord(t, c)
		cursor := r.Cursor()
		results := make(chan error, 2)
		for range 2 {
			go func() {
				p, err := cursor.ReadNext(context.Background(), nil)
				if err == nil && !slices.Equal(p.Lines, []string{"once"}) {
					t.Errorf("unexpected read: %+v", p)
				}
				results <- err
			}()
		}
		synctest.Wait()
		add(t, r, "once\n")
		synctest.Wait()
		if err := <-results; err != nil {
			t.Fatal(err)
		}
		c.Close()
		if err := <-results; err != ErrClosed {
			t.Fatalf("blocked reader after close: %v", err)
		}
		if _, err := cursor.ReadNext(context.Background(), nil); err != ErrClosed {
			t.Fatal(err)
		}
	})
}
