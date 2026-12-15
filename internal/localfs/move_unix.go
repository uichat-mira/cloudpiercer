//go:build linux || darwin

package localfs

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Root.Rename accepts only one root. For two grants use their open parent
// descriptors and the final entry names, never an absolute path.
func renameBetweenRoots(ctx context.Context, src *os.Root, from string, dst *os.Root, to string) error {
	a, err := src.OpenFile(filepath.Dir(from), dirFlags, 0)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := dst.OpenFile(filepath.Dir(to), dirFlags, 0)
	if err != nil {
		return err
	}
	defer b.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	return unix.Renameat(int(a.Fd()), filepath.Base(from), int(b.Fd()), filepath.Base(to))
}

func isCrossDevice(err error) bool     { return errors.Is(err, unix.EXDEV) }
func isMoveLink(info fs.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
