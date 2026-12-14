package localfs

import (
	"os"
	"syscall"
	"time"
)

const dirFlags = os.O_RDONLY
const regularFlags = os.O_RDONLY

func searchEntry(name string, info os.FileInfo) (hidden, skip bool) {
	attrs := info.Sys().(*syscall.Win32FileAttributeData).FileAttributes
	// The granted root is already bound. Never recurse into a child
	// junction or request data from another kind of reparse point.
	return name[0] == '.' || attrs&syscall.FILE_ATTRIBUTE_HIDDEN != 0,
		attrs&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func metadata(root *os.Root, rel string) (os.FileInfo, time.Time, time.Time, error) {
	info, err := root.Stat(rel)
	if err != nil {
		return nil, time.Time{}, time.Time{}, err
	}
	stat := info.Sys().(*syscall.Win32FileAttributeData)
	return info, time.Unix(0, stat.CreationTime.Nanoseconds()), time.Unix(0, stat.LastAccessTime.Nanoseconds()), nil
}
