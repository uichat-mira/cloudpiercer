package localfs

import (
	"errors"
	"io/fs"
	"os"
)

// Keep the original Darwin restriction on editing existing files.
func checkSource(_ *os.File, old, current fs.FileInfo, edit bool) (replacementCheck, error) {
	if edit && (old.Mode() != 0600 || !sameEditMetadata(old, current)) {
		return nil, errors.ErrUnsupported
	}
	return nil, nil
}
