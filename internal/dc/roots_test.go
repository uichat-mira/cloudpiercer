package dc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckedDirectory(t *testing.T) {
	name, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(name)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, tc := range []struct {
		label, path string
		want        error
	}{
		{"same object", name, nil},
		{"different object", t.TempDir(), fs.ErrPermission},
	} {
		t.Run(tc.label, func(t *testing.T) {
			info, err := os.Lstat(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := checkedDirectory(root, info)
			if !errors.Is(err, tc.want) {
				t.Fatalf("checkedDirectory = %v, want %v", err, tc.want)
			}
			if tc.want == nil && !os.SameFile(got, info) {
				t.Fatal("validated identity differs from the granted directory")
			}
			if tc.want != nil && got != nil {
				t.Fatal("returned identity for unapproved directory")
			}
		})
	}
}
