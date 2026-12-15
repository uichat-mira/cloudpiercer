package localfs

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Linux atomic replacement preserves the original ordinary file metadata
// using the pinned source and staging descriptors. Android retains its
// existing app-private SELinux handling until its separate platform work.
func checkSource(f *os.File, old, current fs.FileInfo, edit bool) (replacementCheck, error) {
	if edit {
		if !sameEditMetadata(old, current) {
			return nil, fs.ErrInvalid
		}
		if runtime.GOOS != "android" {
			// Do not recreate privileged executable metadata on modified bytes.
			if old.Mode()&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
				return nil, errors.ErrUnsupported
			}
			return func(tmp *os.File) error {
				now, err := f.Stat()
				if err != nil {
					return err
				}
				if !sameEditMetadata(old, now) {
					return fs.ErrInvalid
				}
				return copyLinuxEditMetadata(f, tmp, old)
			}, nil
		}
		switch old.Mode() {
		case 0600, 0640, 0644:
		default:
			return nil, errors.ErrUnsupported
		}
	}
	if runtime.GOOS != "android" {
		return nil, nil
	}
	label, err := fileLabel(f)
	if err != nil {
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

// Linux xattrs are copied via the existing native syscall binding. The
// kernel owns the ACL representation, permissions and validation.
func editAttributes(f *os.File) (map[string][]byte, error) {
	fd := int(f.Fd())
	n, err := unix.Flistxattr(fd, nil)
	if errors.Is(err, unix.ENOTSUP) {
		return nil, nil
	}
	if err != nil || n == 0 {
		return nil, err
	}
	names := make([]byte, n)
	n, err = unix.Flistxattr(fd, names)
	if err != nil {
		return nil, err
	}
	attrs := make(map[string][]byte)
	for _, name := range strings.Split(strings.TrimSuffix(string(names[:n]), "\x00"), "\x00") {
		if name == "" {
			continue
		}
		size, err := unix.Fgetxattr(fd, name, nil)
		if err != nil {
			return nil, err
		}
		value := make([]byte, size)
		size, err = unix.Fgetxattr(fd, name, value)
		if err != nil {
			return nil, err
		}
		if size > len(value) {
			return nil, fs.ErrInvalid
		}
		attrs[name] = value[:size]
	}
	runtime.KeepAlive(f)
	return attrs, nil
}

func copyLinuxEditMetadata(src, dst *os.File, old fs.FileInfo) error {
	attrs, err := editAttributes(src)
	if err != nil {
		return err
	}
	// File capabilities and content-integrity signatures cannot be
	// transplanted onto changed bytes.
	for _, name := range []string{"security.capability", "security.ima", "security.evm"} {
		if _, ok := attrs[name]; ok {
			return errors.ErrUnsupported
		}
	}
	staged, err := dst.Stat()
	if err != nil {
		return err
	}
	a, b := old.Sys().(*syscall.Stat_t), staged.Sys().(*syscall.Stat_t)
	if a.Uid != b.Uid || a.Gid != b.Gid {
		if err := dst.Chown(int(a.Uid), int(a.Gid)); err != nil {
			return err
		}
	}
	current, err := editAttributes(dst)
	if err != nil {
		return err
	}
	fd := int(dst.Fd())
	// A default directory ACL may have been inherited by staging. Remove
	// extra attributes rather than publishing metadata absent on the source.
	for name := range current {
		if _, ok := attrs[name]; !ok {
			if err := unix.Fremovexattr(fd, name); err != nil {
				return err
			}
		}
	}
	for name, value := range attrs {
		if previous, ok := current[name]; ok && bytes.Equal(previous, value) {
			continue
		}
		if err := unix.Fsetxattr(fd, name, value, 0); err != nil {
			return err
		}
	}
	// chmod after ACL copy preserves the source mask and ordinary mode.
	if err := prepareEditMode(dst, old); err != nil {
		return err
	}
	actual, err := editAttributes(dst)
	if err != nil {
		return err
	}
	if len(actual) != len(attrs) {
		return errors.New("staged file attributes differ from source")
	}
	for name, value := range attrs {
		if got, ok := actual[name]; !ok || !bytes.Equal(got, value) {
			return errors.New("staged file attributes differ from source")
		}
	}
	return nil
}

func sameEditMetadata(old, current fs.FileInfo) bool {
	a := old.Sys().(*syscall.Stat_t)
	b := current.Sys().(*syscall.Stat_t)
	return old.Mode() == current.Mode() && a.Nlink == 1 && b.Nlink == 1 &&
		a.Uid == b.Uid && a.Gid == b.Gid && a.Ctim == b.Ctim
}

// Android app-private files can have an OS-assigned SELinux label. Require
// the same label on the staging file. Never set labels, copy ACLs or accept
// unknown attributes. Used only by the deferred Android implementation.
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
	if runtime.GOOS == "android" {
		if _, err := fileLabel(f); err != nil {
			return err
		}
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
	if err := f.Chmod(old.Mode()); err != nil {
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
