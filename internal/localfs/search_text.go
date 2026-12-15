//go:build linux || darwin || windows

// Content subset of Desktop Commander v0.3.5 src/search-manager.ts
// (buildRipgrepArgs, parseLine, keptText), d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package localfs

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
)

const (
	maxSearchRows   = 1024
	maxSearchOutput = 256 << 10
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
	MaxResults    int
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
	if plan.window < 0 || q.MaxResults < 0 || len(q.Pattern) == 0 || len(q.Pattern) > 256 ||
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

// SearchText collects results for direct callers, keeping the existing
// response budget. The scanner itself visits rows incrementally.
func (r *Roots) SearchText(ctx context.Context, dir string, q TextQuery) (TextResults, error) {
	var result TextResults
	remaining := maxSearchOutput
	err := r.VisitText(ctx, dir, q, func(row TextRow) error {
		remaining -= len(row.File) + len(row.Match)
		if remaining < 0 || len(result.Rows) == maxSearchRows {
			return ErrSearchLimit
		}
		result.Rows = append(result.Rows, row)
		if !row.Context {
			result.TotalMatches++
		}
		return nil
	})
	if err != nil {
		return TextResults{}, err
	}
	return result, nil
}

func (r *Roots) VisitText(ctx context.Context, dir string, q TextQuery, emit func(TextRow) error) error {
	root, rel, plan, err := r.textSearchPlan(dir, q)
	if err != nil {
		return err
	}
	// A failed result publication is not a recoverable file read error:
	// abort rather than continuing to scan after a broken result store.
	var publishErr error
	scan := textScan{term: plan.term, window: plan.window, maxMatches: q.MaxResults, emit: func(row TextRow) error {
		publishErr = emit(row)
		return publishErr
	}}
	var firstReadErr error
	visible := searchVisibility{dirs: q.IncludeHidden, files: q.IncludeHidden || plan.positive}
	err = walkSearchTarget(ctx, root, rel, visible, func(relative, name string) int {
		decision := 0
		for _, entry := range plan.filters {
			if matchesSearchGlob(strings.TrimPrefix(entry, "!"), relative, name, true) {
				decision = 1
				if strings.HasPrefix(entry, "!") {
					decision = -1
				}
			}
		}
		return decision
	}, func(child, name string) error {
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
		err = scan.file(ctx, root, child)
		if err == nil || publishErr != nil || ctx.Err() != nil || errors.Is(err, errSearchSatisfied) {
			return err
		}
		// ripgrep keeps searching readable files after a per-file failure.
		// Retain one diagnostic instead of accumulating unbounded errors.
		if firstReadErr == nil {
			firstReadErr = err
		}
		return nil
	})
	if errors.Is(err, errSearchSatisfied) {
		err = nil
	}
	return errors.Join(err, firstReadErr)
}

// Keep the original regular-file and identity checks, but stream the
// data instead of imposing read_file's whole-file size limit.
func openSearchFile(ctx context.Context, root *os.Root, name string) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.ErrUnsupported
	}
	f, err := root.OpenFile(name, regularFlags, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) {
		f.Close()
		if err != nil {
			return nil, err
		}
		return nil, fs.ErrInvalid
	}
	return f, nil
}

// Keep the existing binary exclusion contract without allocating a whole
// file. Carry an incomplete UTF-8 rune over the read boundary.
func isSearchText(ctx context.Context, f *os.File) (bool, error) {
	buf := make([]byte, 64*1024+utf8.UTFMax)
	carry := 0
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n, err := f.Read(buf[carry:])
		if err != nil && err != io.EOF {
			return false, err
		}
		data := buf[:carry+n]
		if bytes.IndexByte(data, 0) >= 0 {
			return false, nil
		}
		end := len(data)
		if err != io.EOF {
			start := max(0, end-(utf8.UTFMax-1))
			for i := end - 1; i >= start; i-- {
				if utf8.RuneStart(data[i]) {
					if !utf8.FullRune(data[i:]) {
						end = i
					}
					break
				}
			}
		}
		if !utf8.Valid(data[:end]) {
			return false, nil
		}
		carry = copy(buf, data[end:])
		if err == io.EOF {
			if carry != 0 {
				return false, nil
			}
			_, err = f.Seek(0, io.SeekStart)
			return err == nil, err
		}
		if n == 0 {
			return false, io.ErrNoProgress
		}
	}
}

// One line is the largest matching unit. The current explicit limit is
// the upstream V8 max string length / 2 (64-bit Node); a longer line is
// a reported error until the skipped-line outcome is ported.
const maxSearchLineBytes = 268435440

func readSearchLine(ctx context.Context, r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		part, err := r.ReadSlice('\n')
		if len(part) > maxSearchLineBytes-len(line) {
			return nil, ErrSearchLimit
		}
		if err == bufio.ErrBufferFull {
			line = append(line, part...)
			continue
		}
		if len(line) == 0 {
			line = part
		} else {
			line = append(line, part...)
		}
		return bytes.TrimSuffix(line, []byte{'\n'}), err
	}
}

type textScan struct {
	term                        *regexp.Regexp
	window, maxMatches, matches int
	emit                        func(TextRow) error
}

func (s *textScan) file(ctx context.Context, root *os.Root, child string) error {
	f, err := openSearchFile(ctx, root, child)
	if err != nil {
		return err
	}
	defer f.Close()
	text, err := isSearchText(ctx, f)
	if err != nil || !text {
		return err
	}
	file := filepath.ToSlash(child)
	reader := bufio.NewReaderSize(f, 64*1024)
	// A second cursor replays only previously unreported leading lines.
	// This permits arbitrary context windows without retaining the window
	// in memory. ReadAt does not move the primary scanner's file offset.
	leading := bufio.NewReaderSize(io.NewSectionReader(f, 0, math.MaxInt64), 64*1024)
	nextLeading, reported, trailing := 1, 0, 0
	for n := 1; ; n++ {
		line, err := readSearchLine(ctx, reader)
		if err != nil && err != io.EOF {
			return err
		}
		if err == io.EOF && len(line) == 0 {
			break
		}
		if !utf8.Valid(line) || bytes.IndexByte(line, 0) >= 0 {
			return fs.ErrInvalid
		}
		capped := s.maxMatches > 0 && s.matches >= s.maxMatches
		if capped && trailing == 0 {
			return errSearchSatisfied
		}
		indices := s.term.FindIndex(line)
		if !capped && indices != nil {
			if s.window > 0 {
				start := max(reported+1, n-s.window)
				for nextLeading < n {
					prev, err := readSearchLine(ctx, leading)
					if err != nil {
						return err
					}
					if nextLeading >= start {
						if err := s.emit(TextRow{File: file, Line: nextLeading, Match: searchPreview(prev, true), Context: true}); err != nil {
							return err
						}
					}
					nextLeading++
				}
			}
			match := line[indices[0]:indices[1]]
			if len(match) == 0 {
				match = line
			}
			if err := s.emit(TextRow{File: file, Line: n, Match: searchPreview(match, false)}); err != nil {
				return err
			}
			s.matches++
			reported = n
			trailing = s.window
			if s.maxMatches > 0 && s.matches >= s.maxMatches && trailing == 0 {
				return errSearchSatisfied
			}
		} else if trailing > 0 {
			if err := s.emit(TextRow{File: file, Line: n, Match: searchPreview(line, true), Context: true}); err != nil {
				return err
			}
			reported = n
			trailing--
			if capped && trailing == 0 {
				return errSearchSatisfied
			}
		}
		if err == io.EOF {
			break
		}
	}
	if s.maxMatches > 0 && s.matches >= s.maxMatches {
		return errSearchSatisfied
	}
	return nil
}

func searchPreview(text []byte, contextLine bool) string {
	if contextLine {
		text = bytes.TrimSpace(text)
	}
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
	return string(text)
}
