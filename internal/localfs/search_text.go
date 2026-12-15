//go:build linux || darwin || windows

// Content subset of Desktop Commander v0.3.5 src/search-manager.ts
// (buildRipgrepArgs, parseLine, keptText), d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package localfs

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
)

const (
	maxSearchFiles   = 256
	maxSearchFile    = 1 << 20
	maxSearchScan    = 4 << 20
	maxSearchContext = 5
	maxSearchRows    = 1024
	maxSearchOutput  = 256 << 10
)

var ErrSearchLimit = errors.New("text search exceeds local limit")

// TextQuery follows DC defaults. Literal disables regex syntax; CaseSensitive
// overrides default insensitive matching. Nil ContextLines defaults to five.
type TextQuery struct {
	Pattern       string
	FilePattern   string
	IncludeHidden bool
	CaseSensitive bool
	Literal       bool
	ContextLines  *int
}

type TextRow struct {
	File    string // slash-separated, relative to the selected root
	Line    int    // one-based
	Match   string
	Context bool
}

type TextResults struct {
	Rows         []TextRow
	TotalMatches int // excludes context
}

// CheckTextSearch validates the grant and options without reading files.
// CheckTextSearch validates a search target and compiles the same query
// used by the scan, before assigning a session.
func (r *Roots) CheckTextSearch(dir string, q TextQuery) error {
	_, _, _, err := r.textSearchPlan(dir, q)
	return err
}

type textPlan struct {
	term     *regexp.Regexp
	window   int
	filters  []string
	positive bool
}

func (r *Roots) textSearchPlan(dir string, q TextQuery) (*os.Root, string, textPlan, error) {
	var plan textPlan
	if len(dir) > 4096 {
		return nil, "", plan, fs.ErrInvalid
	}
	root, rel, err := r.locate(dir)
	if err != nil {
		return nil, "", plan, err
	}
	plan.window = 5
	if q.ContextLines != nil {
		plan.window = *q.ContextLines
	}
	if plan.window < 0 || plan.window > maxSearchContext || len(q.Pattern) == 0 || len(q.Pattern) > 256 ||
		!utf8.ValidString(q.Pattern) || strings.ContainsAny(q.Pattern, "\x00\r\n") {
		return nil, "", plan, fs.ErrInvalid
	}
	pattern := q.Pattern
	if q.Literal {
		pattern = regexp.QuoteMeta(pattern)
	}
	if !q.CaseSensitive {
		pattern = "(?i)" + pattern
	}
	plan.term, err = regexp.Compile(pattern)
	if err != nil {
		return nil, "", plan, fs.ErrInvalid
	}
	plan.filters, plan.positive, err = searchFilters(q.FilePattern)
	if err != nil {
		return nil, "", plan, err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, "", plan, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, "", plan, errors.ErrUnsupported
	}
	return root, rel, plan, nil
}

func searchFilters(pattern string) (filters []string, positive bool, err error) {
	if len(pattern) > 4096 {
		return nil, false, fs.ErrInvalid
	}
	for _, entry := range strings.Split(pattern, "|") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		glob := strings.TrimPrefix(entry, "!")
		if glob == "" || !doublestar.ValidatePattern(glob) {
			return nil, false, fs.ErrInvalid
		}
		filters = append(filters, entry)
		positive = positive || !strings.HasPrefix(entry, "!")
	}
	return
}

// Ripgrep's positive and negative -g filters apply in order. Delegate
// recursive glob matching to doublestar, not a second filesystem walker.
func (p textPlan) selects(relative, name string) bool {
	allowed := !p.positive
	for _, entry := range p.filters {
		exclude := strings.HasPrefix(entry, "!")
		glob := strings.TrimPrefix(entry, "!")
		if matchesSearchGlob(glob, relative, name, true) {
			allowed = !exclude
		}
	}
	return allowed
}

// SearchText scans regular text files through the existing grant. A binary
// candidate is not a search failure. Snapshot budgets still bound this slice.
func (r *Roots) SearchText(ctx context.Context, dir string, q TextQuery) (TextResults, error) {
	root, rel, plan, err := r.textSearchPlan(dir, q)
	if err != nil {
		return TextResults{}, err
	}
	scan := textScan{term: plan.term, window: plan.window, remaining: maxSearchOutput}
	files, budget := maxSearchFiles, maxSearchScan
	visible := searchVisibility{dirs: q.IncludeHidden, files: q.IncludeHidden || plan.positive}
	err = walkSearchTarget(ctx, root, rel, visible, func(child, name string) error {
		relative, err := filepath.Rel(rel, child)
		if err != nil {
			return err
		}
		if relative == "." {
			relative = name
		}
		if !plan.selects(filepath.ToSlash(relative), name) {
			return nil
		}
		if files == 0 {
			return ErrSearchLimit
		}
		files--
		data, err := readRegular(ctx, root, child, min(maxSearchFile, budget))
		if err != nil {
			return err
		}
		budget -= len(data)
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		return scan.file(ctx, filepath.ToSlash(child), data)
	})
	if err != nil {
		return TextResults{}, err
	}
	if err := ctx.Err(); err != nil {
		return TextResults{}, err
	}
	return scan.results, nil
}

type textScan struct {
	term      *regexp.Regexp
	window    int
	remaining int
	results   TextResults
}

func (s *textScan) file(ctx context.Context, file string, data []byte) error {
	// Retain only unreported leading context. A match resets the trailing
	// window, so adjacent matches never duplicate a row or cross files.
	var pending [maxSearchContext][]byte
	count, trailing := 0, 0
	for n := 1; len(data) != 0; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, rest, _ := bytes.Cut(data, []byte{'\n'})
		data = rest
		if indices := s.term.FindIndex(line); indices != nil {
			match := line[indices[0]:indices[1]]
			if len(match) == 0 {
				match = line
			}
			for i, prev := range pending[:count] {
				if err := s.add(file, n-count+i, prev, true); err != nil {
					return err
				}
			}
			if err := s.add(file, n, match, false); err != nil {
				return err
			}
			count, trailing = 0, s.window
		} else if trailing > 0 {
			if err := s.add(file, n, line, true); err != nil {
				return err
			}
			trailing--
		} else if s.window > 0 {
			if count == s.window {
				copy(pending[:], pending[1:count])
				count--
			}
			pending[count] = line
			count++
		}
	}
	return nil
}

func (s *textScan) add(file string, line int, text []byte, contextLine bool) error {
	if contextLine {
		text = bytes.TrimSpace(text)
	}
	// DC retains 100 UTF-16 units plus one to indicate more. Keep a valid
	// UTF-8 prefix even if the last rune would straddle the boundary.
	units := 0
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRune(text[i:])
		units += utf16.RuneLen(r)
		if units > 101 {
			text = text[:i]
			break
		}
		i += size
	}
	s.remaining -= len(file) + len(text)
	if s.remaining < 0 || len(s.results.Rows) == maxSearchRows {
		return ErrSearchLimit
	}
	s.results.Rows = append(s.results.Rows, TextRow{File: file, Line: line, Match: string(text), Context: contextLine})
	if !contextLine {
		s.results.TotalMatches++
	}
	return nil
}
