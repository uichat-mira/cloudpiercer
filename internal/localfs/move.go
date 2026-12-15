//go:build linux || darwin || windows

package localfs

import (
	"context"
	"errors"
	"io/fs"
)

// MoveRegular renames a regular entry. Resolve both grants before inspecting
// either path. No copy/delete fallback across volumes.
func (r *Roots) MoveRegular(ctx context.Context, source, destination string) error {
	src, from, err := r.locateEntry(source)
	if err != nil {
		return err
	}
	dst, to, err := r.locateEntry(destination)
	if err != nil {
		return err
	}
	r.mutations.Lock()
	defer r.mutations.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	old, err := src.Lstat(from)
	if err != nil {
		return err
	}
	if !old.Mode().IsRegular() {
		return errors.ErrUnsupported
	}
	current, err := dst.Lstat(to)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if current != nil && !current.Mode().IsRegular() {
		return errors.ErrUnsupported
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if src == dst {
		return src.Rename(from, to)
	}
	return renameBetweenRoots(ctx, src, from, dst, to)
}
