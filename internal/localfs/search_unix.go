//go:build linux || darwin

package localfs

import "os"

func searchEntry(name string, info os.FileInfo) (hidden, skip bool) {
	return name[0] == '.', info.Mode()&os.ModeSymlink != 0
}
