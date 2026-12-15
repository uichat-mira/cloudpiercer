//go:build linux || darwin

package dcgrant_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

// Use the current ordinary user's OS denial, including in Termux private
// storage. Direct reads fail; live searches retain the verified prefix.
func TestUnprivilegedScanPermission(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an ordinary OS user")
	}
	g, root := directoryGrant(t, append([]string{"read_file"}, searchTools...)...)
	seed(t, root, "a.txt", "sample")
	seed(t, root, "b.txt", "sample")
	seed(t, root, "c.txt", "sample")
	if err := os.Chmod(filepath.Join(root, "b.txt"), 0); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if text, err := g.ReadFile(ctx, "b.txt", 0, nil); !errors.Is(err, fs.ErrPermission) || text != "" || strings.Contains(err.Error(), root) {
		t.Fatal("read denial", text, err)
	}
	q := localfs.TextQuery{Pattern: "sample"}
	if got, err := g.SearchText(ctx, ".", q); !errors.Is(err, fs.ErrPermission) || got.TotalMatches != 0 || len(got.Rows) != 0 || strings.Contains(err.Error(), root) {
		t.Fatal("partial results or wrong error", got, err)
	}
	run, err := g.BeginTextSearch(ctx, ".", q)
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Wait(); !errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), root) {
		t.Fatal(err)
	}
	p, err := g.GetMoreSearchResults(ctx, run.ID, 0, nil)
	if err != nil || !p.IsComplete || p.Outcome != "partial" || p.TotalMatches != 2 || len(p.Rows) != 2 || p.Rows[0].File != "a.txt" || p.Rows[1].File != "c.txt" {
		t.Fatal(p, err)
	}
	if ids, err := g.ListSearches(ctx); err != nil || len(ids) != 1 || ids[0] != run.ID {
		t.Fatal(ids, err)
	}
	t.Log("read denied; live session retained both accessible rows and partial outcome after the denied file")
}
