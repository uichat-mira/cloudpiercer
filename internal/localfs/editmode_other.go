//go:build darwin || windows

package localfs

import (
	"errors"
	"io/fs"
	"os"
)

// Keep the existing restriction outside Linux.
func checkEditSource(_ *os.File, old, current fs.FileInfo) error {
	if old.Mode() != 0600 || !sameEditMetadata(old, current) {
		return errors.ErrUnsupported
	}
	return nil
}

func sameEditMetadata(old, current fs.FileInfo) bool { return old.Mode() == current.Mode() }

func prepareEditMode(f *os.File, old fs.FileInfo) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Mode() != old.Mode() {
		return errors.ErrUnsupported
	}
	return nil
}
