package localfs

import (
	"os"
	"syscall"
	"time"
)

const dirFlags = syscall.O_DIRECTORY
const regularFlags = syscall.O_NONBLOCK

func metadata(root *os.Root, rel string) (os.FileInfo, time.Time, time.Time, error) {
	info, err := root.Stat(rel)
	if err != nil {
		return nil, time.Time{}, time.Time{}, err
	}
	stat := info.Sys().(*syscall.Stat_t)
	return info, time.Unix(stat.Birthtimespec.Unix()), time.Unix(stat.Atimespec.Unix()), nil
}
