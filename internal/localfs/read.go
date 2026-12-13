//go:build linux || darwin || windows

package localfs

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
)

// ReadRegular reads a bounded snapshot through one selected grant. Do not
// follow a final link or open a directory, pipe or device as a text file.
func (r *Roots) ReadRegular(ctx context.Context, name string, limit int) ([]byte, error) {
	root, rel, err := r.locate(name)
	if err != nil {
		return nil, err
	}
	return readRegular(ctx, root, rel, limit)
}

var ErrFileLimit = errors.New("file exceeds local size limit")

func readRegular(ctx context.Context, root *os.Root, rel string, limit int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	before, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.ErrUnsupported
	}
	f, err := root.OpenFile(rel, regularFlags, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !s.Mode().IsRegular() || !os.SameFile(before, s) {
		return nil, fs.ErrInvalid
	}
	if s.Size() < 0 || s.Size() > int64(limit) {
		return nil, ErrFileLimit
	}
	// Detect a size change instead of returning a truncated prefix.
	buf := make([]byte, int(s.Size())+1)
	for pos := 0; pos < len(buf); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := f.Read(buf[pos:min(pos+64*1024, len(buf))])
		pos += n
		if err == io.EOF && pos == len(buf)-1 {
			return buf[:pos], nil
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, io.ErrNoProgress
		}
	}
	return nil, errors.New("file changed while reading")
}
