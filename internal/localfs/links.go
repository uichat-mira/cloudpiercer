package localfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// Port DC v0.3.5 src/tools/filesystem.ts resolveRealPath/resolveEntryPath
// (MIT; docs/evidence/rel016/LICENSE). Resolve each component with the
// already pinned os.Root instead of opening a host path after validation.
// Absolute link targets are translated only into that same granted root.
func (r *Roots) locate(name string) (*os.Root, string, error) {
	return r.resolve(name, false)
}

// Entry operations keep the final spelling, as DC's resolveEntryPath does.
func (r *Roots) locateEntry(name string) (*os.Root, string, error) {
	return r.resolve(name, true)
}

func (r *Roots) resolve(name string, entry bool) (*os.Root, string, error) {
	root, rel, err := r.selectRoot(name)
	if err != nil {
		return nil, "", err
	}
	var leaf string
	if entry && rel != "." {
		leaf, rel = filepath.Base(rel), filepath.Dir(rel)
	}
	var resolved []string
	todo := pathParts(rel)
	links := 0
	for len(todo) > 0 {
		part := todo[0]
		todo = todo[1:]
		switch part {
		case ".":
			continue
		case "..":
			if len(resolved) == 0 {
				return nil, "", fs.ErrPermission
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}
		candidate := filepath.Join(append(resolved, part)...)
		info, err := root.Lstat(candidate)
		if err == nil && r.isPrivate(info) {
			return nil, "", fs.ErrPermission
		}
		if errors.Is(err, fs.ErrNotExist) {
			// Missing components stay beneath the resolved parent, just
			// as the upstream resolver does for a new/dangling target.
			resolved = append(resolved, part)
			continue
		}
		if err != nil {
			return nil, "", err
		}
		if info.Mode()&os.ModeSymlink == 0 &&
			!(runtime.GOOS == "windows" && info.Mode()&os.ModeIrregular != 0) {
			if len(todo) > 0 && !info.IsDir() {
				return nil, "", syscall.ENOTDIR
			}
			resolved = append(resolved, part)
			continue
		}
		links++
		if links > 40 { // DC's MAX_LINKS_FOLLOWED
			return nil, "", syscall.ELOOP
		}
		target, err := root.Readlink(candidate)
		if err != nil {
			return nil, "", err
		}
		if runtime.GOOS == "windows" && !ordinaryWindowsPath(target) {
			return nil, "", fs.ErrPermission
		}
		if filepath.IsAbs(target) {
			parts, err := r.absoluteLinkParts(root, target)
			if err != nil {
				return nil, "", err
			}
			resolved = nil
			todo = append(parts, todo...)
		} else {
			if filepath.VolumeName(target) != "" {
				return nil, "", fs.ErrPermission
			}
			// Do not Clean the target first: a link's a/../b must
			// resolve a before processing '..'.
			todo = append(pathParts(target), todo...)
		}
	}
	if leaf != "" {
		resolved = append(resolved, leaf)
		if len(r.private) > 0 {
			name := filepath.Join(resolved...)
			if info, err := root.Lstat(name); err == nil && r.isPrivate(info) {
				return nil, "", fs.ErrPermission
			}
			for _, p := range r.privatePaths {
				if child, err := filepath.Rel(filepath.Join(root.Name(), name), p); err == nil && filepath.IsLocal(child) {
					return nil, "", fs.ErrPermission
				}
			}
		}
	}
	if len(resolved) == 0 {
		return root, ".", nil
	}
	return root, filepath.Join(resolved...), nil
}

func pathParts(name string) []string {
	return strings.FieldsFunc(name, func(c rune) bool {
		return c == '/' || runtime.GOOS == "windows" && c == '\\'
	})
}

// Match only a known spelling of this already authorized directory.
// Preserve the suffix's components instead of cleaning away link/.. pairs.
func (r *Roots) absoluteLinkParts(root *os.Root, target string) ([]string, error) {
	volume := filepath.VolumeName(target)
	parts := pathParts(target[len(volume):])
	for _, binding := range r.dirs {
		if binding.root != root {
			continue
		}
		base := pathParts(binding.name[len(filepath.VolumeName(binding.name)):])
		if len(parts) < len(base) {
			continue
		}
		prefix := volume + string(os.PathSeparator) + filepath.Join(parts[:len(base)]...)
		if rel, err := filepath.Rel(binding.name, prefix); err == nil && rel == "." {
			return parts[len(base):], nil
		}
	}
	return nil, fs.ErrPermission
}
