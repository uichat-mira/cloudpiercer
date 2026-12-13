package localfs

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// Restrict edits to ordinary, singly linked files. An extended ACL can
// change the meaning of the group bits. Never enable one by copying a mode.
func checkEditSource(f *os.File, old, current fs.FileInfo) error {
	switch old.Mode() {
	case 0600, 0640, 0644:
	default:
		return errors.ErrUnsupported
	}
	if !sameEditMetadata(old, current) {
		return fs.ErrInvalid
	}
	return checkEditAttributes(f)
}

func sameEditMetadata(old, current fs.FileInfo) bool {
	a := old.Sys().(*syscall.Stat_t)
	b := current.Sys().(*syscall.Stat_t)
	return old.Mode() == current.Mode() && a.Nlink == 1 && b.Nlink == 1 &&
		a.Uid == b.Uid && a.Gid == b.Gid && a.Ctim == b.Ctim
}

func checkEditAttributes(f *os.File) error {
	n, err := unix.Flistxattr(int(f.Fd()), nil)
	if err != nil {
		return err
	}
	if n != 0 {
		return errors.ErrUnsupported
	}
	return nil
}

func prepareEditMode(f *os.File, old fs.FileInfo) error {
	// A default ACL on the parent can reach even a new 0600 file.
	if err := checkEditAttributes(f); err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	src := old.Sys().(*syscall.Stat_t)
	dst := info.Sys().(*syscall.Stat_t)
	if dst.Nlink != 1 || dst.Uid != src.Uid || dst.Gid != src.Gid {
		return errors.ErrUnsupported
	}
	if err := f.Chmod(old.Mode().Perm()); err != nil {
		return err
	}
	info, err = f.Stat()
	if err != nil {
		return err
	}
	if info.Mode() != old.Mode() {
		return errors.ErrUnsupported
	}
	return nil
}
