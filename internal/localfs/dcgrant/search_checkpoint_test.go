//go:build linux || darwin || windows

package dcgrant

import (
	"context"
	"sync"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

// Pause only the test scan's first cancellation check during directory
// traversal. The real deadline, grant, scanner, publication and cleanup run
// unchanged. Holding the check also models I/O that hasn't returned yet.
type scanCheckpoint struct {
	context.Context
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (c *scanCheckpoint) Err() error {
	c.once.Do(func() {
		close(c.entered)
		<-c.release
	})
	return c.Context.Err()
}

// HoldTextScan is compiled only into the test binary. No mutable hook or
// replacement scanner is installed on the grant.
func (g *Grant) HoldTextScan(t *testing.T, ctx context.Context, dir string) (SearchRun, <-chan struct{}, func()) {
	t.Helper()
	work, err := g.prepareSearch(ctx, dir, localfs.FileQuery{Pattern: ""}, &localfs.TextQuery{Pattern: "hit"})
	if err != nil {
		t.Fatal(err)
	}
	gate := &scanCheckpoint{Context: work.ctx, entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(gate.release) })
	t.Cleanup(release)
	work.ctx = gate
	go work.run()
	select {
	case <-gate.entered:
		return work.handle, gate.Done(), release
	case <-work.handle.scan.done:
		t.Fatalf("scan ended before checkpoint: %v", work.handle.Wait())
	}
	return SearchRun{}, nil, nil
}

// HoldReadyScan parks a real nonempty result immediately before the single
// publication decision. Stop must still be able to win at this point.
func (g *Grant) HoldReadyScan(t *testing.T, ctx context.Context, root string) (SearchRun, func()) {
	t.Helper()
	work, err := g.prepareSearch(ctx, root, localfs.FileQuery{Pattern: "*.txt"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = work.scanRows()
	snap := work.handle.scan.snapshot
	if err != nil || snap.rows.count == 0 {
		work.finish(err)
		t.Fatalf("expected prepared rows: %v, %v", snap, err)
	}
	release := sync.OnceFunc(func() { work.finish(nil) })
	t.Cleanup(release)
	return work.handle, release
}
