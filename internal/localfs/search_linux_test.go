package localfs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSearchFileNamesBeyondListingDepth(t *testing.T) {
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
	deep := filepath.Join(strings.Repeat("d/", maxDepth), "deep.txt")
	if err := root.WriteFile(deep, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := r.SearchFileNames(t.Context(), ".", FileQuery{Pattern: "*.txt"}); err != nil || !slices.Equal(got, []string{"a.txt", filepath.ToSlash(deep)}) {
		t.Fatalf("deep search: %q %v", got, err)
	}
}
