//go:build !windows

package secretfile

import (
	"fmt"
	"os"
)

func Mkdir(path string) error {
	return os.Mkdir(path, 0700)
}

func CheckPrivate(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("must be private (0700 directory or 0600 file), not a symlink")
	}
	return nil
}
