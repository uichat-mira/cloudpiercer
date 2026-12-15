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
// For an explicitly configured directory alias the config retains its
// spelling and Root.Name identifies its independently validated target.
func LoadWithRoots(path string, protected ...string) (Config, []*os.Root, error) {
	// On these targets os.Root tracks a name instead of a directory handle.
	if runtime.GOOS == "js" || runtime.GOOS == "plan9" {
		return Config{}, nil, errors.ErrUnsupported
	}
	var roots []*os.Root
	var hasJunction bool
	pin := func(name string) (os.FileInfo, error) {
		expected, err := os.Lstat(name)
		if err != nil {
			return nil, err
		}
		if runtime.GOOS == "windows" && expected.Mode()&os.ModeIrregular != 0 {
			// EvalSymlinks can preserve a directory junction's name. Lstat
			// describes that entry, while Stat identifies the target object.
			target, err := junctionTarget(name)
			if err != nil {
				return nil, err
			}
			expected, err = os.Stat(name)
			if err != nil {
				return nil, err
			}
			name = target
			hasJunction = true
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
	var configured []string
	cfg, err := load(path, pin, &configured, true, protected...)
	if err == nil && hasJunction {
		err = validateTargets(cfg, roots, append(protected, path)...)
	}
	if err == nil {
		err = recheckRoots(roots)
	}
	if err == nil {
		err = validatePinnedWorkingDirectory(&cfg, roots, configured)
	}
	if err != nil {
		for _, root := range roots {
			err = errors.Join(err, root.Close())
		}
		return Config{}, nil, err
	}
	// The trusted grant's original directory spelling is an alias of the
	// pinned object, not a second grant. The local adapter verifies the
	// alias's identity before binding it. The phase-one Load stays canonical.
	for i := range configured {
		cfg.AllowedDirectories[i] = filepath.Clean(configured[i])
	}
	return cfg, roots, nil
}

// Only support a junction to an ordinary drive-letter directory. Readlink
// knows the Windows mount-point tag and rejects unrelated reparse points.
func junctionTarget(name string) (string, error) {
	target, err := os.Readlink(name)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) || len(filepath.VolumeName(target)) != 2 {
		return "", fs.ErrPermission
	}
	target, err = filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(target)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || len(filepath.VolumeName(target)) != 2 || filepath.Dir(target) == target {
		return "", fs.ErrPermission
	}
	return target, nil
}

// The configured names have passed the grant checks. Apply those same
// rules to target names using the retained handles. A protected state
// directory that is itself an unresolved junction is ambiguous here.
func validateTargets(cfg Config, roots []*os.Root, protected ...string) error {
	state, err := os.Lstat(cfg.StateDir)
	if err != nil {
		return err
	}
	if !state.IsDir() {
		return fs.ErrPermission
	}
	// Validate the target names on a private copy. Retain the configured
	// junction spelling only if all the same exclusions succeed twice.
	cfg.AllowedDirectories = make([]string, len(roots))
	pinned := make(map[string]*os.Root, len(roots))
	for i, root := range roots {
		cfg.AllowedDirectories[i] = root.Name()
		pinned[root.Name()] = root
	}
	return cfg.validateGrantWithStat(func(name string) (os.FileInfo, error) {
		root := pinned[name]
		if root == nil {
			return nil, fs.ErrPermission
		}
		return root.Stat(".")
	}, protected...)
}

// Resolve cwd through the already pinned target before canonicalization.
// Windows EvalSymlinks can preserve a junction name but fail on its child.
// The file-only containment and private-state checks use the actual targets.
func validatePinnedWorkingDirectory(cfg *Config, roots []*os.Root, configured []string) error {
	checked := *cfg
	checked.AllowedDirectories = make([]string, len(roots))
	for i, root := range roots {
		checked.AllowedDirectories[i] = root.Name()
	}
	if checked.WorkingDirectory != "" {
	outer:
		for i, name := range cfg.AllowedDirectories {
			for _, alias := range []string{name, filepath.Clean(configured[i])} {
				if !within(alias, checked.WorkingDirectory) {
					continue
				}
				rel, err := filepath.Rel(alias, checked.WorkingDirectory)
				if err != nil {
					return err
				}
				checked.WorkingDirectory = filepath.Join(roots[i].Name(), rel)
				break outer
			}
		}
	}
	if err := checked.validateWorkingDirectory(); err != nil {
		return err
	}
	cfg.WorkingDirectory = checked.WorkingDirectory
	return nil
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
