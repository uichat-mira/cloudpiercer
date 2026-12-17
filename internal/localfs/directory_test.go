//go:build linux || darwin || windows

package localfs

import (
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
	l := listing{root: dir, roots: &Roots{}}
	if err := l.walk(t.Context(), ".", "", 1); err != nil || l.text.String() != "[DIR] one" {
		t.Fatal(err)
	}
	for i := 0; i < 16385; i++ {
		if err := l.line(strings.Repeat("a", 64)); err != nil {
			t.Fatal(err)
		}
	}
	if l.text.Len() != len("[DIR] one")+16385*65 {
		t.Fatal("truncated listing")
	}
}

func TestDirectoryPartial(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	l := listing{root: dir, roots: &Roots{}}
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
