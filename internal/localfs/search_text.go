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
)

const (
	maxSearchFiles   = 256
	maxSearchFile    = 1 << 20
	maxSearchScan    = 4 << 20
	maxSearchLine    = 16 << 10
	maxSearchContext = 5
	maxSearchRows    = 1024
	maxSearchOutput  = 256 << 10
)

var ErrSearchLimit = errors.New("text search exceeds local limit")

// TextQuery accepts plain terms only. Nil ContextLines uses DC's default of five.
type TextQuery struct {
	Pattern       string
	FilePattern   string
	IncludeHidden bool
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
func (r *Roots) CheckTextSearch(dir string, q TextQuery) error {
	_, _, err := r.textSearchRoot(dir, q)
	return err
}

func (r *Roots) textSearchRoot(dir string, q TextQuery) (*os.Root, int, error) {
	if len(dir) > 4096 {
		return nil, 0, fs.ErrInvalid
	}
	root, err := r.searchRoot(dir)
	if err != nil {
		return nil, 0, err
	}
	window := 5
	if q.ContextLines != nil {
		window = *q.ContextLines
	}
	if window < 0 || window > maxSearchContext || len(q.Pattern) == 0 || len(q.Pattern) > 256 ||
		!utf8.ValidString(q.Pattern) || strings.ContainsAny(q.Pattern, "\x00\r\n") {
		return nil, 0, fs.ErrInvalid
	}
	if regexp.QuoteMeta(q.Pattern) != q.Pattern || (q.FilePattern != "" && q.FilePattern != "*.txt") {
		return nil, 0, errors.ErrUnsupported
	}
	return root, window, nil
}

// SearchText scans regular UTF-8 files on one grant. The caller must authorize
// start_search. Any read, cancellation or budget error discards all results.
func (r *Roots) SearchText(ctx context.Context, dir string, q TextQuery) (TextResults, error) {
	root, window, err := r.textSearchRoot(dir, q)
	if err != nil {
		return TextResults{}, err
	}
	term, err := regexp.Compile("(?i)" + regexp.QuoteMeta(q.Pattern))
	if err != nil {
		return TextResults{}, err
	}
	scan := textScan{term: term, window: window, remaining: maxSearchOutput}
	files, budget := maxSearchFiles, maxSearchScan
	// A positive -g filter can admit hidden files but does not enter
	// hidden directories. Windows also has a filesystem hidden attribute.
	visible := searchVisibility{dirs: q.IncludeHidden, files: q.IncludeHidden || q.FilePattern != ""}
	err = walkSearchFiles(ctx, root, visible, func(child, name string) error {
		if q.FilePattern != "" && !strings.HasSuffix(name, ".txt") {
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
			return errors.ErrUnsupported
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
		if len(line) > maxSearchLine {
			return ErrSearchLimit
		}
		if match := s.term.Find(line); match != nil {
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
