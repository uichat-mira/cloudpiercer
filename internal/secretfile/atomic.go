// Package secretfile writes private state without exposing partial contents.
package secretfile

import (
	"os"
	"path/filepath"
)

// Write replaces a file atomically. The directory must be private and on the
// same filesystem; callers serialize competing updates.
func Write(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".private-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
