//go:build linux || darwin || windows

package localfs

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
)

// WriteRegular uses the filesystem's ordinary create, truncate and append
// operations, as DC does. It does not require links or a writable sibling.
func (r *Roots) WriteRegular(ctx context.Context, name string, appendMode bool, data []byte, validate func(fs.FileInfo, io.Reader) error) error {
	root, rel, err := r.locate(name)
	if err != nil {
		return err
	}
	r.mutations.Lock()
	defer r.mutations.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	old, err := root.Lstat(rel)
	flags := os.O_WRONLY | regularFlags
	if appendMode {
		flags |= os.O_APPEND
	}
	if errors.Is(err, fs.ErrNotExist) {
		if validate != nil {
			if err := validate(nil, nil); err != nil {
				return err
			}
		}
		flags |= os.O_CREATE | os.O_EXCL
	} else if err != nil {
		return err
	} else {
		if !old.Mode().IsRegular() {
			return errors.ErrUnsupported
		}
		if validate != nil {
			flags = (flags &^ os.O_WRONLY) | os.O_RDWR
		}
	}
	f, err := root.OpenFile(rel, flags, 0666)
	if err != nil {
		return err
	}
	defer f.Close()
	if old != nil {
		current, err := f.Stat()
		if err != nil {
			return err
		}
		if !os.SameFile(old, current) {
			return fs.ErrInvalid
		}
		if validate != nil {
			if err := validate(current, f); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !appendMode {
			if err := f.Truncate(0); err != nil {
				return err
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return err
			}
		}
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Close()
}
