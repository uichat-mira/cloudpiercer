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
// Relative symlinks must stay within the selected root. Absolute symlinks
// are rejected even for in-tree targets. Windows junctions and other name
// surrogate reparse points are subject to the platform's os.Root handling.
// This does not isolate mounts, hard links or special files. Grant setup must
// bind the intended directories before handing their handles to this package.
package localfs

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Roots borrows one generation's directory handles in grant order.
type Roots struct {
	mutations sync.Mutex // Serialize replacements and moves within this grant.
	dirs      []*os.Root
	home      string
}

// New takes handles opened with the validated, canonical AllowedDirectories
// and the provider's private home (never the ambient user's home). The caller
// owns the handles and must close them after use. Home grants no access.
func New(dirs []*os.Root, home string) (*Roots, error) {
	if len(dirs) == 0 || !filepath.IsAbs(home) {
		return nil, fs.ErrInvalid
	}
	for _, dir := range dirs {
		if dir == nil {
			return nil, fs.ErrInvalid
		}
		name := dir.Name()
		if !filepath.IsAbs(name) || filepath.Clean(name) != name || filepath.Dir(name) == name {
			return nil, fs.ErrInvalid
		}
	}
	return &Roots{dirs: slices.Clone(dirs), home: home}, nil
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
	dir, rel, err := r.locate(name)
	if err != nil {
		return nil, err
	}
	return dir.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

// locate only selects a handle. Keep the relative name private so a caller
// cannot accidentally check a path here and reopen it by name outside Root.
// DC's validatePath applies path.resolve to the request before realpath.
// Join and Rel deliberately clean the request in that order. Link targets
// encountered during the actual open are resolved by os.Root alone.
func (r *Roots) locate(name string) (*os.Root, string, error) {
	if name == "" || len(r.dirs) == 0 {
		return nil, "", fs.ErrInvalid
	}
	switch {
	case name == "~" || strings.HasPrefix(name, "~/"):
		name = filepath.Join(r.home, name[1:])
	case !filepath.IsAbs(name):
		// Never consult a Windows drive's ambient working directory.
		if filepath.VolumeName(name) != "" || os.IsPathSeparator(name[0]) {
			return nil, "", fs.ErrPermission
		}
		// The managed provider runs in the first allowed directory.
		name = filepath.Join(r.dirs[0].Name(), name)
	}
	for _, dir := range r.dirs {
		rel, err := filepath.Rel(dir.Name(), name)
		if err == nil && filepath.IsLocal(rel) {
			return dir, rel, nil
		}
	}
	return nil, "", fs.ErrPermission
}
