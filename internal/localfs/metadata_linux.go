package localfs

import (
	"os"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const dirFlags = unix.O_DIRECTORY
const regularFlags = unix.O_NONBLOCK

func metadata(root *os.Root, rel string) (os.FileInfo, time.Time, time.Time, error) {
	// O_PATH obtains metadata without opening the file for I/O. With
	// os.Root's O_NOFOLLOW a final symlink remains a link and is rejected.
	f, err := root.OpenFile(rel, unix.O_PATH, 0)
	if err != nil {
		return nil, time.Time{}, time.Time{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, time.Time{}, err
	}
	// Android app processes cannot assume statx is available under the OS
	// syscall policy. Use the open handle's stat data, never ctime as birth.
	if runtime.GOOS == "android" {
		at := info.Sys().(*syscall.Stat_t).Atim
		return info, time.Time{}, time.Unix(int64(at.Sec), int64(at.Nsec)), nil
	}
	var stat unix.Statx_t
	if err := unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_BTIME|unix.STATX_ATIME, &stat); err != nil {
		return nil, time.Time{}, time.Time{}, err
	}
	var created, accessed time.Time
	if stat.Mask&unix.STATX_BTIME != 0 {
		created = time.Unix(stat.Btime.Sec, int64(stat.Btime.Nsec))
	}
	if stat.Mask&unix.STATX_ATIME != 0 {
		accessed = time.Unix(stat.Atime.Sec, int64(stat.Atime.Nsec))
	}
	return info, created, accessed, nil
}
