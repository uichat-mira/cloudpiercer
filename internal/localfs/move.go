//go:build linux || darwin || windows

package localfs

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrMoveSourceRetained reports that the destination has been published
// but the original could not be safely removed. Do not retry blindly.
var ErrMoveSourceRetained = errors.New("destination published; source retained or partially removed")

// Move follows DC v0.3.5 src/utils/rename.ts (MIT; see
// docs/evidence/rel016/LICENSE): rename the entry, fall back only on a
// cross-device error, publish the complete copy before removing its source.
func (r *Roots) Move(ctx context.Context, source, destination string) error {
	src, from, err := r.locateEntry(source)
	if err != nil {
		return err
	}
	dst, to, err := r.locateEntry(destination)
	if err != nil {
		return err
	}
	if from == "." || to == "." {
		return fs.ErrPermission
	}
	r.mutations.Lock()
	defer r.mutations.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	aRelative, bRelative := filepath.Dir(from), filepath.Dir(to)
	a, err := src.OpenRoot(aRelative)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := dst.OpenRoot(bRelative)
	if err != nil {
		return err
	}
	defer b.Close()
	from, to = filepath.Base(from), filepath.Base(to)
	old, err := a.Lstat(from)
	if err != nil {
		return err
	}
	if old.IsDir() && !isMoveLink(old) {
		// Refuse a directory move into itself, including through overlapping roots.
		sourcePath := filepath.Join(a.Name(), from)
		targetPath := filepath.Join(b.Name(), to)
		if relative, e := filepath.Rel(sourcePath, targetPath); e == nil && filepath.IsLocal(relative) && relative != "." {
			return fs.ErrInvalid
		}
	}
	// Keep the entry semantics, including a dangling link.
	if err := ctx.Err(); err != nil {
		return err
	}
	if src == dst {
		err = src.Rename(filepath.Join(aRelative, from), filepath.Join(bRelative, to))
	} else {
		err = renameBetweenRoots(ctx, a, from, b, to)
	}
	if !isCrossDevice(err) {
		return err
	}
	return moveAcrossVolumes(ctx, a, from, b, to, old)
}

func moveAcrossVolumes(ctx context.Context, src *os.Root, from string, dst *os.Root, to string, old fs.FileInfo) (err error) {
	// An exclusive directory on the destination volume owns the partial copy.
	stage := ".cloudpiercer-moving-" + rand.Text()
	if err = dst.Mkdir(stage, 0700); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dst.RemoveAll(stage)) }()
	staging, err := dst.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer staging.Close()
	if err = copyMoveEntry(ctx, src, from, staging, "entry"); err != nil {
		return err
	}
	// Do not publish a snapshot of a source that was replaced during copying.
	now, err := src.Lstat(from)
	if err != nil {
		return err
	}
	if !os.SameFile(old, now) || old.Size() != now.Size() || !old.ModTime().Equal(now.ModTime()) {
		return fs.ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = renameBetweenRoots(ctx, staging, "entry", dst, to); err != nil {
		return err
	}
	// The destination is committed. Never delete it or retry the move if
	// removing the original fails. Report the partial outcome.
	current, err := src.Lstat(from)
	if err != nil {
		return errors.Join(ErrMoveSourceRetained, err)
	}
	if !os.SameFile(old, current) || old.Size() != current.Size() || !old.ModTime().Equal(current.ModTime()) {
		return ErrMoveSourceRetained
	}
	if err = src.RemoveAll(from); err != nil {
		return errors.Join(ErrMoveSourceRetained, err)
	}
	return nil
}

// Adapt the traversal in Go os.CopyFS to use pinned roots on both sides.
// Preserve links verbatim; never copy their targets or traverse them.
func copyMoveEntry(ctx context.Context, src *os.Root, from string, dst *os.Root, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := src.Lstat(from)
	if err != nil {
		return err
	}
	switch {
	case isMoveLink(info):
		target, err := src.Readlink(from)
		if err != nil {
			return err
		}
		return dst.Symlink(target, to)
	case info.IsDir():
		current, _, accessed, err := metadata(src, from)
		if err != nil {
			return err
		}
		if !os.SameFile(info, current) {
			return fs.ErrInvalid
		}

		if err := dst.Mkdir(to, 0700); err != nil {
			return err
		}
		dir, err := src.OpenRoot(from)
		if err != nil {
			return err
		}
		defer dir.Close()
		opened, err := dir.Stat(".")
		if err != nil {
			return err
		}
		if !os.SameFile(info, opened) {
			return fs.ErrInvalid
		}
		entries, err := fs.ReadDir(dir.FS(), ".")
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyMoveEntry(ctx, dir, entry.Name(), dst, filepath.Join(to, entry.Name())); err != nil {
				return err
			}
		}
		if err := dst.Chmod(to, info.Mode().Perm()); err != nil {
			return err
		}
		return dst.Chtimes(to, accessed, info.ModTime())
	case info.Mode().IsRegular():
		current, _, accessed, err := metadata(src, from)
		if err != nil {
			return err
		}
		if !os.SameFile(info, current) {
			return fs.ErrInvalid
		}

		f, err := src.OpenFile(from, regularFlags|os.O_RDONLY, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		opened, err := f.Stat()
		if err != nil {
			return err
		}
		if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
			return fs.ErrInvalid
		}
		out, err := dst.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			return err
		}
		_, err = io.Copy(out, moveReader{ctx, f})
		if err == nil {
			current, e := f.Stat()
			err = e
			if err == nil && (opened.Size() != current.Size() || !opened.ModTime().Equal(current.ModTime())) {
				err = fs.ErrInvalid
			}
		}
		if err == nil {
			err = out.Chmod(info.Mode().Perm())
		}
		if err == nil {
			err = out.Sync()
		}
		if err = errors.Join(err, out.Close()); err != nil {
			return err
		}
		return dst.Chtimes(to, accessed, info.ModTime())
	default:
		return errors.ErrUnsupported
	}
}

type moveReader struct {
	ctx context.Context
	io.Reader
}

func (r moveReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
