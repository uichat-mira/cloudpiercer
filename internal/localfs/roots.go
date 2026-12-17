// Package localfs opens paths under an already authorized set of directory
// handles. The dcgrant subpackage prepares handles using the managed grant.
// Never derive a root from a request.
//
// The cwd and home semantics follow Desktop Commander 0.3.5, expandHome and
// validatePath in src/tools/filesystem.ts (MIT, © 2024-2025 Eduard Ruzga
// and Desktop Commander Contributors):
// https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/tools/filesystem.ts#L340
//
// On Unix and Windows, os.Root resolves components during the operation.
// Links must stay within the selected root. Absolute in-root targets are
// translated to relative paths before invoking the pinned Root.
// This does not isolate mounts, hard links or special files. Grant setup must
// bind the intended directories before handing their handles to this package.
package localfs

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Roots borrows one generation's directory handles in grant order.
type Roots struct {
	mutations    sync.Mutex // Serialize replacements and moves within this grant.
	dirs         []rootBinding
	home         string
	cwd          string
	private      []os.FileInfo
	privatePaths []string
}

type rootBinding struct {
	name string
	root *os.Root
}

// New takes handles opened with the validated, canonical AllowedDirectories
// and the provider's private home (never the ambient user's home). The caller
// owns the handles and must close them after use. Home grants no access.
// Optional configured names must come from the same checked grant in order.
func New(dirs []*os.Root, home string, configured ...string) (*Roots, error) {
	if len(dirs) == 0 || dirs[0] == nil {
		return nil, fs.ErrInvalid
	}
	return NewAt(dirs, home, dirs[0].Name(), configured...)
}

// NewAt borrows the validated provider working directory. Relative names
// are still resolved only inside the pinned directory grants.
func NewAt(dirs []*os.Root, home, cwd string, configured ...string) (*Roots, error) {
	if !filepath.IsAbs(cwd) {
		return nil, fs.ErrInvalid
	}
	if len(dirs) == 0 || !filepath.IsAbs(home) || len(configured) != 0 && len(configured) != len(dirs) {
		return nil, fs.ErrInvalid
	}
	r := &Roots{dirs: make([]rootBinding, 0, len(dirs)), home: home, cwd: cwd}
	for i, dir := range dirs {
		if dir == nil {
			return nil, fs.ErrInvalid
		}
		name := dir.Name()
		if runtime.GOOS == "windows" && (!ordinaryWindowsPath(name) || !ordinaryWindowsPath(home)) {
			return nil, fs.ErrPermission
		}
		if !filepath.IsAbs(name) || filepath.Clean(name) != name {
			return nil, fs.ErrInvalid
		}
		if len(configured) != 0 && configured[i] != name {
			// Only grant setup can supply a configured alias. Verify its
			// identity here and route both spellings through the same handle.
			alias := configured[i]
			if (runtime.GOOS == "windows" && !ordinaryWindowsPath(alias)) || !filepath.IsAbs(alias) ||
				filepath.Clean(alias) != alias || filepath.Dir(alias) == alias {
				return nil, fs.ErrPermission
			}
			target, err := os.Stat(alias)
			if err != nil {
				return nil, err
			}
			bound, err := dir.Stat(".")
			if err != nil {
				return nil, err
			}
			if !os.SameFile(target, bound) {
				return nil, fs.ErrPermission
			}
			r.dirs = append(r.dirs, rootBinding{alias, dir})
		}
		r.dirs = append(r.dirs, rootBinding{name, dir})
	}
	return r, nil
}

// Open opens a file or directory for reading. The caller closes the file.
func (r *Roots) Open(name string) (*os.File, error) {
	dir, rel, err := r.locate(name)
	if err != nil {
		return nil, err
	}
	return dir.Open(rel)
}

// CreateNew requests mode 0600 under an existing parent. An existing
// final entry, including a symlink, is never replaced. The caller closes it.
func (r *Roots) CreateNew(name string) (*os.File, error) {
	dir, rel, err := r.locateEntry(name)
	if err != nil {
		return nil, err
	}
	return dir.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

// selectRoot only selects a handle. Keep the relative name private so a caller
// cannot accidentally check a path here and reopen it by name outside Root.
// DC's validatePath applies path.resolve to the request before realpath.
// Join and Rel deliberately clean the request in that order. Link targets
// are handled within that pinned root by resolve.
func (r *Roots) selectRoot(name string) (*os.Root, string, error) {
	if name == "" || len(r.dirs) == 0 {
		return nil, "", fs.ErrInvalid
	}
	// Reject ambiguous Windows spellings before Join or Rel cleans them.
	// Never resolve an input path outside the already pinned directory.
	if runtime.GOOS == "windows" && !ordinaryWindowsPath(name) {
		return nil, "", fs.ErrPermission
	}
	switch {
	case name == "~" || strings.HasPrefix(name, "~/"):
		name = filepath.Join(r.home, name[1:])
	case !filepath.IsAbs(name):
		// Never consult a Windows drive's ambient working directory.
		if filepath.VolumeName(name) != "" || os.IsPathSeparator(name[0]) {
			return nil, "", fs.ErrPermission
		}
		// The host selects cwd independently of the file roots.
		name = filepath.Join(r.cwd, name)
	}
	for _, dir := range r.dirs {
		rel, err := filepath.Rel(dir.name, name)
		if err == nil && filepath.IsLocal(rel) {
			return dir.root, rel, nil
		}
	}
	return nil, "", fs.ErrPermission
}

// DisplayPath resolves a name for metadata after a successful operation.
func (r *Roots) DisplayPath(name string) string {
	if name == "~" || strings.HasPrefix(name, "~/") {
		return filepath.Join(r.home, name[1:])
	}
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(r.cwd, name)
}

// Protect records device-owned objects by identity, including aliases and hard links.
// The caller sets these before publishing the grant.
func (r *Roots) Protect(paths ...string) error {
	for _, name := range paths {
		if name == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(name)
		if err != nil {
			return err
		}
		info, err := os.Stat(real)
		if err != nil {
			return err
		}
		r.private = append(r.private, info)
		r.privatePaths = append(r.privatePaths, real)
	}
	return nil
}
func (r *Roots) isPrivate(info os.FileInfo) bool {
	for _, object := range r.private {
		if os.SameFile(info, object) {
			return true
		}
	}
	return false
}
