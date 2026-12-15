package localfs

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestSearchFileNamesDepthLimit(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	r, err := New([]*os.Root{root}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("a.txt", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.MkdirAll(strings.Repeat("d/", maxDepth), 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := r.SearchFileNames(t.Context(), ".", FileQuery{Pattern: "*.txt"}); !errors.Is(err, errListLimit) || got != nil {
		t.Fatalf("expected limit error without partial hits, got %q, %v", got, err)
	}
}
