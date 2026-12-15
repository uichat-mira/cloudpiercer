package localfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"sync"
	"syscall"

	"github.com/ebitengine/purego"
)

// Apple copyfile.h: COPYFILE_METADATA = COPYFILE_ACL | COPYFILE_STAT |
// COPYFILE_XATTR. Copy metadata only, never the original payload.
const copyfileMetadata uint32 = 7

type darwinFileAPI struct {
	copyMetadata func(int32, int32, uintptr, uint32) int32
	errno        func() *int32
}

var darwinFileFunctions = sync.OnceValues(func() (darwinFileAPI, error) {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return darwinFileAPI{}, err
	}
	copySymbol, err := purego.Dlsym(lib, "fcopyfile")
	if err != nil {
		purego.Dlclose(lib)
		return darwinFileAPI{}, err
	}
	errnoSymbol, err := purego.Dlsym(lib, "__error")
	if err != nil {
		purego.Dlclose(lib)
		return darwinFileAPI{}, err
	}
	var api darwinFileAPI
	purego.RegisterFunc(&api.copyMetadata, copySymbol)
	purego.RegisterFunc(&api.errno, errnoSymbol)
	return api, nil
})

func copyDarwinMetadata(src, dst *os.File) error {
	api, err := darwinFileFunctions()
	if err != nil {
		return err
	}
	// errno is thread-local. The source and destination are both opened
	// beneath the granted parent, not looked up again by host path.
	runtime.LockOSThread()
	result := api.copyMetadata(int32(src.Fd()), int32(dst.Fd()), 0, copyfileMetadata)
	var errno syscall.Errno
	if result != 0 {
		errno = syscall.Errno(*api.errno())
	}
	runtime.UnlockOSThread()
	runtime.KeepAlive(src)
	runtime.KeepAlive(dst)
	if result != 0 {
		if errno != 0 {
			return fmt.Errorf("fcopyfile metadata: %w", errno)
		}
		return errors.New("fcopyfile metadata failed")
	}
	return nil
}

func sameEditMetadata(old, current fs.FileInfo) bool {
	a, b := old.Sys().(*syscall.Stat_t), current.Sys().(*syscall.Stat_t)
	return old.Mode() == current.Mode() && a.Uid == b.Uid && a.Gid == b.Gid && a.Nlink == b.Nlink && a.Flags == b.Flags && a.Ctimespec == b.Ctimespec
}

func checkSource(f *os.File, old, current fs.FileInfo, edit bool) (replacementCheck, error) {
	if !edit {
		return nil, nil
	}
	if !sameEditMetadata(old, current) {
		return nil, fs.ErrInvalid
	}
	return func(tmp *os.File) error {
		now, err := f.Stat()
		if err != nil {
			return err
		}
		if !sameEditMetadata(old, now) {
			return fs.ErrInvalid
		}
		if err := copyDarwinMetadata(f, tmp); err != nil {
			return err
		}
		return prepareEditMode(tmp, old)
	}, nil
}

func prepareEditMode(f *os.File, old fs.FileInfo) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	a, b := old.Sys().(*syscall.Stat_t), info.Sys().(*syscall.Stat_t)
	if old.Mode() != info.Mode() || a.Uid != b.Uid || a.Gid != b.Gid {
		return errors.New("staged file metadata differs from source")
	}
	return nil
}
