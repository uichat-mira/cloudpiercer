//go:build darwin || windows

package localfs

import (
	"errors"
	"io/fs"
	"os"
)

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
