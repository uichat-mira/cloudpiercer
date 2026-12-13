//go:build linux || darwin || windows

package localfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectoryBudget(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "one"), 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	l := listing{root: dir, remaining: 0}
	if err := l.walk(t.Context(), ".", "", 1); !errors.Is(err, errListLimit) {
		t.Fatalf("entry budget: %v", err)
	}
	if err := l.line(strings.Repeat("a", maxText)); err != nil {
		t.Fatal(err)
	}
	if err := l.line("over"); !errors.Is(err, errListLimit) {
		t.Fatalf("byte budget: %v", err)
	}
}

func TestDirectoryPartial(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	l := listing{root: dir, remaining: maxEntries}
	if err := l.line("[DIR] gone"); err != nil {
		t.Fatal(err)
	}
	// A child seen in the parent is gone by the time it is visited.
	if err := l.walk(t.Context(), "gone", "gone", 1); err != nil {
		t.Fatal(err)
	}
	if got := l.text.String(); got != "[DIR] gone\n[NOT_FOUND] gone — path does not exist" {
		t.Fatalf("partial result: %q", got)
	}
}
