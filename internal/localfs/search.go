//go:build linux || darwin || windows

// Filename subset of Desktop Commander v0.3.5 src/search-manager.ts
// (isExactFilename, buildRipgrepArgs), d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package localfs

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
)

var filenameExtension = regexp.MustCompile(`\.[a-zA-Z0-9]+$`)

// FileQuery mirrors the original DC file-search options. A positive
// filePattern narrows the main filename glob rather than broadening it.
type FileQuery struct {
	Pattern, FilePattern                  string
	MaxResults                            int
	IncludeHidden, CaseSensitive, Literal bool
}

// ExactFilename uses the same extension and wildcard rule as DC v0.3.5.
func (q FileQuery) ExactFilename() bool {
	return filenameExtension.MatchString(q.Pattern) && (q.Literal || !strings.ContainsAny(q.Pattern, "*?[]{}"))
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
	if q.MaxResults < 0 || q.Pattern == "" || !utf8.ValidString(q.Pattern) || strings.ContainsAny(q.Pattern, "\x00\r\n") {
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

// SearchFileNames collects the scanner's results for direct callers. The
// visitor is also the publication boundary for the search session.
func (r *Roots) SearchFileNames(ctx context.Context, dir string, q FileQuery) ([]string, error) {
	var matches []string
	remaining := maxText
	err := r.VisitFileNames(ctx, dir, q, func(name string) error {
		remaining -= len(name)
		if remaining < 0 {
			return errListLimit
		}
		matches = append(matches, name)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return matches, nil
}

var errSearchSatisfied = errors.New("requested search result count reached")

func (r *Roots) VisitFileNames(ctx context.Context, dir string, q FileQuery, emit func(string) error) error {
	root, rel, plan, err := r.fileSearchPlan(dir, q)
	if err != nil {
		return err
	}
	matches := 0
	err = r.walkSearchTarget(ctx, root, rel, searchVisibility{dirs: q.IncludeHidden, files: true}, func(relative, name string) int {
		for _, filter := range plan.filters {
			if strings.HasPrefix(filter, "!") && matchesSearchGlob(strings.TrimPrefix(filter, "!"), relative, name, plan.caseSensitive) {
				return -1
			}
		}
		if matchesSearchGlob(plan.glob, relative, name, plan.caseSensitive) {
			return 1
		}
		return 0
	}, func(child, name string) error {
		relative, err := filepath.Rel(rel, child)
		if err != nil {
			return err
		}
		if !plan.selects(filepath.ToSlash(relative), name) {
			return nil
		}
		if err := emit(filepath.ToSlash(child)); err != nil {
			return err
		}
		matches++
		if q.MaxResults > 0 && matches >= q.MaxResults {
			return errSearchSatisfied
		}
		return nil
	})
	if errors.Is(err, errSearchSatisfied) {
		return nil
	}
	return err
}

type searchVisibility struct{ dirs, files bool }

// Walk a validated directory or explicit file under the existing pinned root.
func (r *Roots) walkSearchTarget(ctx context.Context, root *os.Root, start string, includeHidden searchVisibility, override func(relative, name string) int, visit func(child, name string) error) error {
	var firstErr error
	record := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}
	var walk func(string, *searchIgnore) error
	walk = func(parent string, inherited *searchIgnore) error {
		rules, err := loadSearchIgnore(ctx, root, parent, inherited)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			record(err)
			// No usable local rules: preserve the inherited rules, and
			// report incomplete results rather than silently succeeding.
			rules = inherited
		}
		dir, err := root.OpenFile(parent, dirFlags, 0)
		if err != nil {
			record(err)
			return nil
		}
		defer dir.Close()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			names, readErr := dir.Readdirnames(128)
			slices.Sort(names)
			for _, name := range names {
				if err := ctx.Err(); err != nil {
					return err
				}
				if !utf8.ValidString(name) || strings.ContainsAny(name, "\r\n") {
					record(errors.ErrUnsupported)
					continue
				}
				child := filepath.Join(parent, name)
				info, err := root.Lstat(child)
				if err != nil {
					record(err)
					continue
				}
				if r.isPrivate(info) {
					continue
				}
				hidden, skip := searchEntry(name, info)
				if skip {
					continue
				}
				relative, err := filepath.Rel(start, child)
				if err != nil {
					return err
				}
				decision := override(filepath.ToSlash(relative), name)
				if decision < 0 || decision == 0 && rules != nil && rules.ignored(child, info.IsDir()) {
					continue
				}
				switch {
				case info.IsDir():
					if includeHidden.dirs || !hidden || decision > 0 {
						if err := walk(child, rules); err != nil {
							return err
						}
					}
				case info.Mode().IsRegular() && (includeHidden.files || !hidden):
					if err := visit(child, name); err != nil {
						return err
					}
				}
			}
			if readErr == io.EOF {
				return nil
			}
			if readErr != nil {
				record(readErr)
				return nil
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := root.Lstat(start)
	if err != nil {
		return err
	}
	if info.IsDir() {
		var inherited *searchIgnore
		var ancestors []string
		for parent := filepath.Dir(start); start != "."; parent = filepath.Dir(parent) {
			ancestors = append(ancestors, parent)
			if parent == "." {
				break
			}
		}
		for i := len(ancestors) - 1; i >= 0; i-- {
			rules, loadErr := loadSearchIgnore(ctx, root, ancestors[i], inherited)
			if loadErr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				record(loadErr)
				continue
			}
			inherited = rules
		}
		err = walk(start, inherited)
		if errors.Is(err, errSearchSatisfied) {
			err = nil
		}
		return errors.Join(err, firstErr)
	}
	if !info.Mode().IsRegular() {
		return errors.ErrUnsupported
	}
	return visit(start, filepath.Base(start))
}
