//go:build linux || darwin || windows

// Filename subset of Desktop Commander v0.3.5 src/search-manager.ts
// (isExactFilename, buildRipgrepArgs), d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package localfs

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	simpleFilename    = regexp.MustCompile(`^[a-zA-Z0-9._ -]*\*?[a-zA-Z0-9._ -]*$`)
	filenameExtension = regexp.MustCompile(`\.[a-zA-Z0-9]+$`)
)

func (r *Roots) searchRoot(dir string) (*os.Root, error) {
	root, rel, err := r.locate(dir)
	if err != nil {
		return nil, err
	}
	if rel != "." {
		return nil, errors.ErrUnsupported
	}
	return root, nil
}

// CheckFileSearch validates the grant and pattern before issuing a session ID.
// The scan uses the same checks when it selects the directory handle.
func (r *Roots) CheckFileSearch(dir, pattern string) error {
	_, err := r.fileSearchRoot(dir, pattern)
	return err
}

func (r *Roots) fileSearchRoot(dir, pattern string) (*os.Root, error) {
	root, err := r.searchRoot(dir)
	if err != nil {
		return nil, err
	}
	if pattern == "" || len(pattern) > 255 {
		return nil, fs.ErrInvalid
	}
	if !simpleFilename.MatchString(pattern) {
		return nil, errors.ErrUnsupported
	}
	return root, nil
}

// SearchFileNames returns slash-separated paths relative to one granted
// directory. The caller must authorize start_search. Only a grant root can
// start this first slice, so no request component is used to open a directory.
func (r *Roots) SearchFileNames(ctx context.Context, dir, pattern string) ([]string, error) {
	root, err := r.fileSearchRoot(dir, pattern)
	if err != nil {
		return nil, err
	}
	glob := strings.ToLower(pattern)
	if !strings.Contains(glob, "*") && !filenameExtension.MatchString(glob) {
		glob = "*" + glob + "*"
	}

	var matches []string
	remaining := maxText
	// A positive glob can admit a dotfile without entering dot directories.
	err = walkSearchFiles(ctx, root, searchVisibility{files: true}, func(child, name string) error {
		ok, err := path.Match(glob, strings.ToLower(name))
		if err != nil || !ok {
			return err
		}
		remaining -= len(child)
		if remaining < 0 {
			return errListLimit
		}
		matches = append(matches, filepath.ToSlash(child))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return matches, nil
}

type searchVisibility struct{ dirs, files bool }

// Directory visibility is separate from each search's file selection.
// Keep the same grant and whole-tree listing budget across all visits.
func walkSearchFiles(ctx context.Context, root *os.Root, includeHidden searchVisibility, visit func(child, name string) error) error {
	return walkSearchTarget(ctx, root, ".", includeHidden, visit)
}

// Walk a validated directory or explicit file under the existing pinned root.
func walkSearchTarget(ctx context.Context, root *os.Root, start string, includeHidden searchVisibility, visit func(child, name string) error) error {
	l := listing{root: root, remaining: maxEntries}
	var walk func(string, int) error
	walk = func(parent string, depth int) error {
		if depth > maxDepth {
			return errListLimit
		}
		names, err := l.read(ctx, parent)
		if err != nil {
			return err
		}
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !utf8.ValidString(name) || strings.ContainsAny(name, "\r\n") {
				return errors.ErrUnsupported
			}
			child := filepath.Join(parent, name)
			info, err := root.Lstat(child)
			if err != nil {
				return err
			}
			hidden, skip := searchEntry(name, info)
			if skip {
				continue
			}
			switch {
			case info.IsDir():
				if includeHidden.dirs || !hidden {
					if err := walk(child, depth+1); err != nil {
						return err
					}
				}
			case info.Mode().IsRegular() && (includeHidden.files || !hidden):
				if err := visit(child, name); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := root.Lstat(start)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return walk(start, 1)
	}
	if !info.Mode().IsRegular() {
		return errors.ErrUnsupported
	}
	return visit(start, filepath.Base(start))
}
