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
	"runtime"
)

// A replacementCheck compares a newly created, still empty staging file
// against metadata sampled through the original writable handle.
// The handle stays open until this callback completes.
type replacementCheck func(*os.File) error

// UpdateRegular builds and publishes one complete file in an existing parent.
// A positive limit requests the previous bytes for a text update. A zero
// limit requests metadata only, e.g. for an explicit byte replacement.
func (r *Roots) UpdateRegular(ctx context.Context, name string, limit int, build func(fs.FileInfo, []byte) ([]byte, error)) error {
	return r.updateRegular(ctx, name, limit, false, build, nil)
}

// EditRegular requires an existing file and checks the edit-specific mode
// constraints before publishing. It never creates a missing target.
func (r *Roots) EditRegular(ctx context.Context, name string, limit int, build func(fs.FileInfo, []byte) ([]byte, error)) error {
	return r.updateRegular(ctx, name, limit, true, build, nil)
}

// StreamRegular keeps the old file pinned while building its atomic replacement.
// The reader is nil for a new file and is closed before publication.
func (r *Roots) StreamRegular(ctx context.Context, name string, stream func(fs.FileInfo, io.Reader, io.Writer) error) error {
	return r.updateRegular(ctx, name, 0, false, nil, stream)
}

func (r *Roots) updateRegular(ctx context.Context, name string, limit int, edit bool, build func(fs.FileInfo, []byte) ([]byte, error), stream func(fs.FileInfo, io.Reader, io.Writer) error) error {
	root, rel, err := r.locate(name)
	if err != nil {
		return err
	}
	r.mutations.Lock()
	defer r.mutations.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, base := filepath.Dir(rel), filepath.Base(rel)
	info, err := root.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || base == "." {
		return errors.ErrUnsupported
	}
	parent, err := root.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	old, err := parent.Lstat(base)
	var data []byte
	var verify replacementCheck
	if err == nil {
		if !old.Mode().IsRegular() {
			return errors.ErrUnsupported
		}
		// A writable parent alone must not grant write access to the file.
		f, err := parent.OpenFile(base, os.O_WRONLY|regularFlags, 0)
		if err != nil {
			return err
		}
		// Darwin's native metadata copy needs the original descriptor.
		// Close before publication on every platform; also close on any
		// refusal or failed build that never reaches staging.
		source := f
		defer func() {
			if source != nil {
				_ = source.Close()
			}
		}()
		current, statErr := f.Stat()
		var check replacementCheck
		if statErr == nil {
			check, statErr = checkSource(f, old, current, edit)
		}
		if statErr != nil {
			return statErr
		}
		verify = func(tmp *os.File) error {
			var err error
			if check != nil {
				err = check(tmp)
			}
			err = errors.Join(err, source.Close())
			source = nil
			return err
		}
		if !os.SameFile(old, current) {
			return fs.ErrInvalid
		}
		if limit > 0 {
			data, err = readRegular(ctx, parent, base, limit)
			if err != nil {
				return err
			}
		}
	} else if edit || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if stream != nil {
		return stage(ctx, parent, base, old, false, verify, nil, func(w io.Writer) error {
			if old == nil {
				return stream(nil, nil, w)
			}
			f, err := parent.OpenFile(base, regularFlags, 0)
			if err != nil {
				return err
			}
			info, err := f.Stat()
			if err == nil && (!os.SameFile(old, info) || info.Size() != old.Size()) {
				err = fs.ErrInvalid
			}
			if err == nil {
				err = stream(old, io.LimitReader(f, old.Size()), w)
			}
			return errors.Join(err, f.Close())
		})
	}
	next, err := build(old, data)
	if err != nil {
		return err
	}
	var finalize replacementCheck
	if edit && runtime.GOOS == "linux" {
		// Keep incomplete Linux staging files private; apply ACLs and
		// attributes only to the complete payload before publication.
		finalize, verify = verify, nil
	}
	return stage(ctx, parent, base, old, edit, verify, finalize, func(w io.Writer) error {
		_, err := w.Write(next)
		return err
	})
}

// Keep the staging entry and destination relative to the same open parent.
// The link/rename is the commit point. Never replay on a later error.
func stage(ctx context.Context, parent *os.Root, base string, old fs.FileInfo, edit bool, verify, finalize replacementCheck, write func(io.Writer) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	temp := ".cloudpiercer-" + rand.Text()
	f, err := parent.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			err = errors.Join(err, parent.Remove(temp))
		}
	}()
	if verify != nil {
		err = verify(f)
	}
	if err == nil {
		err = write(f)
	}
	if err == nil && finalize != nil {
		err = finalize(f)
	}
	if err == nil && edit {
		err = prepareEditMode(f, old)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if old != nil {
		current, err := parent.Lstat(base)
		if err != nil {
			return err
		}
		if !os.SameFile(old, current) || current.Size() != old.Size() || !current.ModTime().Equal(old.ModTime()) ||
			(edit && !sameEditMetadata(old, current)) {
			return errors.New("destination changed during write")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if old == nil {
		// A concurrent creator wins. Never replace its content on a default write.
		return parent.Link(temp, base)
	}
	if err := parent.Rename(temp, base); err != nil {
		return err
	}
	cleanup = false
	return nil
}
