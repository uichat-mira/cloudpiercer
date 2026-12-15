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
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
)

var filenameExtension = regexp.MustCompile(`\.[a-zA-Z0-9]+$`)

// FileQuery mirrors the original DC file-search options. A positive
// filePattern narrows the main filename glob rather than broadening it.
type FileQuery struct {
	Pattern, FilePattern                  string
	IncludeHidden, CaseSensitive, Literal bool
}

type filePlan struct {
	glob          string
	filters       []string
	caseSensitive bool
}

func (r *Roots) CheckFileSearch(dir string, q FileQuery) error {
	_, _, _, err := r.fileSearchPlan(dir, q)
	return err
}

func (r *Roots) fileSearchPlan(dir string, q FileQuery) (*os.Root, string, filePlan, error) {
	var plan filePlan
	root, rel, err := r.locate(dir)
	if err != nil {
		return nil, "", plan, err
	}
	if q.Pattern == "" || len(q.Pattern) > 255 || !utf8.ValidString(q.Pattern) || strings.ContainsAny(q.Pattern, "\x00\r\n") {
		return nil, "", plan, fs.ErrInvalid
	}
	name := q.Pattern
	wildcard := !q.Literal && strings.ContainsAny(name, "*?[]{}")
	if q.Literal {
		name = strings.NewReplacer("\\", "\\\\", "*", "\\*", "?", "\\?", "[", "\\[", "]", "\\]", "{", "\\{", "}", "\\}").Replace(name)
	}
	if !wildcard && !filenameExtension.MatchString(q.Pattern) {
		name = "*" + name + "*"
	}
	if !doublestar.ValidatePattern(name) {
		return nil, "", plan, fs.ErrInvalid
	}
	filters, _, err := searchFilters(q.FilePattern)
	if err != nil {
		return nil, "", plan, err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, "", plan, err
	}
	if !info.IsDir() {
		return nil, "", plan, errors.ErrUnsupported
	}
	return root, rel, filePlan{glob: name, filters: filters, caseSensitive: q.CaseSensitive}, nil
}

// Both content and file search use doublestar for glob syntax. A slash
// anchors the filter to the path below the requested search directory.
func matchesSearchGlob(glob, relative, name string, caseSensitive bool) bool {
	value := name
	if strings.Contains(glob, "/") {
		value = relative
		glob = strings.TrimPrefix(glob, "/")
	}
	if !caseSensitive {
		glob = strings.ToLower(glob)
		value = strings.ToLower(value)
	}
	ok, _ := doublestar.Match(glob, value)
	return ok
}

func (p filePlan) selects(relative, name string) bool {
	if !matchesSearchGlob(p.glob, relative, name, p.caseSensitive) {
		return false
	}
	hasInclude, include := false, false
	for _, filter := range p.filters {
		if strings.HasPrefix(filter, "!") {
			if matchesSearchGlob(strings.TrimPrefix(filter, "!"), relative, name, p.caseSensitive) {
				return false
			}
		} else {
			hasInclude = true
			include = include || matchesSearchGlob(filter, relative, name, p.caseSensitive)
		}
	}
	return !hasInclude || include
}

// SearchFileNames uses the same rooted walker as content search.
func (r *Roots) SearchFileNames(ctx context.Context, dir string, q FileQuery) ([]string, error) {
	root, rel, plan, err := r.fileSearchPlan(dir, q)
	if err != nil {
		return nil, err
	}
	var matches []string
	remaining := maxText
	err = walkSearchTarget(ctx, root, rel, searchVisibility{dirs: q.IncludeHidden, files: true}, func(child, name string) error {
		relative, err := filepath.Rel(rel, child)
		if err != nil {
			return err
		}
		if !plan.selects(filepath.ToSlash(relative), name) {
			return nil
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
