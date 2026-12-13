package localfs

import (
	"os"
	"syscall"
	"time"
)

const dirFlags = os.O_RDONLY
const regularFlags = os.O_RDONLY

func metadata(root *os.Root, rel string) (os.FileInfo, time.Time, time.Time, error) {
	info, err := root.Stat(rel)
	if err != nil {
		return nil, time.Time{}, time.Time{}, err
	}
	stat := info.Sys().(*syscall.Win32FileAttributeData)
	return info, time.Unix(0, stat.CreationTime.Nanoseconds()), time.Unix(0, stat.LastAccessTime.Nanoseconds()), nil
}
