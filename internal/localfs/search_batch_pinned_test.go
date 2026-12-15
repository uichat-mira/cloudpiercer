//go:build darwin || (linux && !android)

package localfs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/ripgrep"
)

func TestRGPinnedBatch(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte("HIT-original\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(dir, "outside")
	if err := os.WriteFile(outside, []byte("HIT-outside\n"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	engine, err := ripgrep.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var rows []TextRow
	s := textScan{engine: engine, query: TextQuery{Pattern: "HIT-.+"}, emit: func(row TextRow) error {
		rows = append(rows, row)
		return nil
	}}
	defer s.closePending()
	for _, name := range []string{"a", "b"} {
		if err := s.queue(t.Context(), root, name); err != nil {
			t.Fatal(err)
		}
	}
	// Replace a selected path after opening its handle, before spawning rg.
	// The child must consume the original inode, not the replacement link.
	if err := os.Rename(filepath.Join(workspace, "a"), filepath.Join(workspace, "renamed")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "a")); err != nil {
		t.Fatal(err)
	}
	if err := s.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows: %+v", rows)
	}
	for _, row := range rows {
		if row.Match != "HIT-original" {
			t.Fatalf("untrusted replacement read: %+v", row)
		}
	}
}
