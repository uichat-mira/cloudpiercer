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

// SearchFileNames returns slash-separated paths relative to one granted
// directory. The caller must authorize start_search. Only a grant root can
// start this first slice, so no request component is used to open a directory.
func (r *Roots) SearchFileNames(ctx context.Context, dir, pattern string) ([]string, error) {
	root, rel, err := r.locate(dir)
	if err != nil {
		return nil, err
	}
	if rel != "." {
		return nil, errors.ErrUnsupported
	}
	if pattern == "" || len(pattern) > 255 {
		return nil, fs.ErrInvalid
	}
	if !simpleFilename.MatchString(pattern) {
		return nil, errors.ErrUnsupported
	}
	glob := strings.ToLower(pattern)
	if !strings.Contains(glob, "*") && !filenameExtension.MatchString(glob) {
		glob = "*" + glob + "*"
	}

	// Share the listing's batched reads and whole-tree entry budget, without
	// its display truncation or its treatment of links as their targets.
	l := listing{root: root, remaining: maxEntries}
	var matches []string
	remaining := maxText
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
			switch {
			case info.IsDir():
				// A positive filename glob can admit a dotfile without
				// enabling traversal of dot directories (REL-018 file-glob).
				if !strings.HasPrefix(name, ".") {
					if err := walk(child, depth+1); err != nil {
						return err
					}
				}
			case info.Mode().IsRegular():
				ok, err := path.Match(glob, strings.ToLower(name))
				if err != nil {
					return err
				}
				if ok {
					remaining -= len(child)
					if remaining < 0 {
						return errListLimit
					}
					matches = append(matches, filepath.ToSlash(child))
				}
			}
		}
		return nil
	}
	if err := walk(rel, 1); err != nil {
		return nil, err
	}
	return matches, nil
}
