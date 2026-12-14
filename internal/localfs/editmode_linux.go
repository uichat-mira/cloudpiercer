package localfs

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

// Restrict edits to ordinary, singly linked files. An extended ACL can
// change the meaning of the group bits. Never enable one by copying a mode.
func checkSource(f *os.File, old, current fs.FileInfo, edit bool) (replacementCheck, error) {
	if edit {
		switch old.Mode() {
		case 0600, 0640, 0644:
		default:
			return nil, errors.ErrUnsupported
		}
		if !sameEditMetadata(old, current) {
			return nil, fs.ErrInvalid
		}
	} else if runtime.GOOS != "android" {
		return nil, nil
	}
	label, err := fileLabel(f)
	if err != nil || runtime.GOOS != "android" {
		return nil, err
	}
	return func(tmp *os.File) error {
		dst, err := fileLabel(tmp)
		if err != nil {
			return err
		}
		if label != dst {
			return errors.ErrUnsupported
		}
		return nil
	}, nil
}

func sameEditMetadata(old, current fs.FileInfo) bool {
	a := old.Sys().(*syscall.Stat_t)
	b := current.Sys().(*syscall.Stat_t)
	return old.Mode() == current.Mode() && a.Nlink == 1 && b.Nlink == 1 &&
		a.Uid == b.Uid && a.Gid == b.Gid && a.Ctim == b.Ctim
}

// Android app-private files can have an OS-assigned SELinux label. Require
// the same label on the staging file. Never set labels, copy ACLs or accept
// unknown attributes. Other Linux targets retain the no-xattrs rule.
func fileLabel(f *os.File) (string, error) {
	n, err := unix.Flistxattr(int(f.Fd()), nil)
	if err != nil || n == 0 {
		return "", err
	}
	const key = "security.selinux"
	if runtime.GOOS != "android" || n != len(key)+1 {
		return "", errors.ErrUnsupported
	}
	var names [len(key) + 1]byte
	n, err = unix.Flistxattr(int(f.Fd()), names[:])
	if err != nil {
		return "", err
	}
	if string(names[:n]) != key+"\x00" {
		return "", errors.ErrUnsupported
	}
	var label [4096]byte
	n, err = unix.Fgetxattr(int(f.Fd()), key, label[:])
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", errors.ErrUnsupported
	}
	return string(label[:n]), nil
}

func prepareEditMode(f *os.File, old fs.FileInfo) error {
	// A default ACL on the parent can reach even a new 0600 file.
	if _, err := fileLabel(f); err != nil {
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
