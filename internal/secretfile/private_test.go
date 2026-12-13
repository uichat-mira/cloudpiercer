package secretfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateStateWriteAndReplace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := Mkdir(dir); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivate(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state")
	for _, value := range []string{"first", "second"} {
		if err := Write(path, []byte(value)); err != nil {
			t.Fatal(err)
		}
		if err := CheckPrivate(path); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil || string(b) != value {
			t.Fatalf("state: %q %v", b, err)
		}
	}
}
