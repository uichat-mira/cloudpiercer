//go:build linux || darwin || windows

package localfs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorktreeIgnoreStaysInPinnedRoot(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "work")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{workspace, filepath.Join(outside, "info"), filepath.Join(workspace, "meta")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range map[string]string{
		filepath.Join(outside, "commondir"):           ".\n",
		filepath.Join(outside, "info", "exclude"):     "keep.txt\n",
		filepath.Join(workspace, "meta", "commondir"): "../../outside\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, target := range []string{outside, filepath.Join(workspace, "meta")} {
		if err := root.WriteFile(".git", []byte("gitdir: "+target+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		rules, err := loadSearchIgnore(t.Context(), root, ".", nil)
		if err != nil || rules.ignored("keep.txt", false) {
			t.Fatal("ungranted metadata affected search", err)
		}
	}
}
