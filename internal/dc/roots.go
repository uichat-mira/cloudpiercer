package dc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// LoadWithRoots applies Load's policy to pinned directory objects. The caller
// owns the returned roots in AllowedDirectories order. Never reopen those
// names to service requests. As in Load, the local configuration, protected
// files and mount topology must be trusted while the grant is prepared.
func LoadWithRoots(path string, protected ...string) (Config, []*os.Root, error) {
	// On these targets os.Root tracks a name instead of a directory handle.
	if runtime.GOOS == "js" || runtime.GOOS == "plan9" {
		return Config{}, nil, errors.ErrUnsupported
	}
	var roots []*os.Root
	pin := func(name string) (os.FileInfo, error) {
		expected, err := os.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !expected.IsDir() {
			return nil, fs.ErrPermission
		}
		root, err := os.OpenRoot(name)
		if err != nil {
			return nil, err
		}
		roots = append(roots, root)
		// The actual directory type check receives the handle's own FileInfo.
		// Keep this very handle live through every remaining grant check.
		return checkedDirectory(root, expected)
	}
	cfg, err := load(path, pin, protected...)
	if err == nil {
		err = recheckRoots(roots)
	}
	if err != nil {
		for _, root := range roots {
			err = errors.Join(err, root.Close())
		}
		return Config{}, nil, err
	}
	return cfg, roots, nil
}

// Check all names again after validation. A mismatch invalidates the entire
// grant. No path lookup can replace a handle that passed the original check.
func recheckRoots(roots []*os.Root) error {
	for _, root := range roots {
		current, err := os.Lstat(root.Name())
		if err != nil {
			return err
		}
		if _, err := checkedDirectory(root, current); err != nil {
			return err
		}
	}
	return nil
}

// checkedDirectory fails closed on an unavailable identity or a changed
// canonical name. SameFile uses device/inode on Unix and volume/file ID on
// Windows. Perform the comparison here, before accepting a grant, since
// Windows can defer looking up a path-based FileInfo's ID until SameFile.
func checkedDirectory(root *os.Root, expected os.FileInfo) (os.FileInfo, error) {
	bound, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	if !os.SameFile(bound, expected) {
		return nil, fs.ErrPermission
	}
	name, err := filepath.EvalSymlinks(root.Name())
	if err != nil {
		return nil, err
	}
	if name != root.Name() {
		return nil, fs.ErrPermission
	}
	return bound, nil
}
