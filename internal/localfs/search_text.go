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
	"golang.org/x/text/encoding"
	textunicode "golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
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
	root, rel, err := r.locate(dir)
	if err != nil {
		return nil, "", plan, err
	}
	plan.window = 5
	if q.ContextLines != nil {
		plan.window = *q.ContextLines
	}
	if plan.window < 0 || q.MaxResults < 0 || len(q.Pattern) == 0 ||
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

func (r *Roots) VisitText(ctx context.Context, dir string, q TextQuery, emit func(TextRow) error, skipped ...func(string)) error {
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
	if len(skipped) > 0 {
		scan.skipped = skipped[0]
	}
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

// ripgrep recognizes UTF-8/UTF-16 BOMs and otherwise searches raw UTF-8
// bytes, even if some bytes are malformed. Decode BOM-marked UTF-16 with
// x/text rather than building a codec. The source remains the pinned file.
func searchSource(f *os.File) (io.ReaderAt, encoding.Encoding, error) {
	var prefix [3]byte
	n, err := f.ReadAt(prefix[:], 0)
	if err != nil && err != io.EOF {
		return nil, nil, err
	}
	switch {
	case n >= 2 && (prefix[0] == 0xff && prefix[1] == 0xfe || prefix[0] == 0xfe && prefix[1] == 0xff):
		return f, textunicode.UTF16(textunicode.LittleEndian, textunicode.ExpectBOM), nil
	case n == 3 && prefix == [3]byte{0xef, 0xbb, 0xbf}:
		return io.NewSectionReader(f, 3, math.MaxInt64-3), nil, nil
	default:
		return f, nil, nil
	}
}

func searchInput(source io.ReaderAt, enc encoding.Encoding) io.Reader {
	var input io.Reader = io.NewSectionReader(source, 0, math.MaxInt64)
	if enc != nil {
		input = transform.NewReader(input, enc.NewDecoder())
	}
	return input
}

func isSearchText(ctx context.Context, input io.Reader) (bool, error) {
	buf := make([]byte, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n, err := input.Read(buf)
		if bytes.IndexByte(buf[:n], 0) >= 0 {
			return false, nil
		}
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if n == 0 {
			return false, io.ErrNoProgress
		}
	}
}

// DC skips ripgrep output longer than half V8's maximum string length.
// Use its 64-bit ceiling for raw input lines; JSON expansion and UTF-16
// accounting differ, so the exact boundary is not byte-for-byte identical.
const maxSearchLineBytes = 268435440

var errSkippedSearchLine = errors.New("search line too long")

// A buffered reader establishes the length first for a multi-chunk line.
// Only lines that fit the upstream limit are replayed into an exact-sized
// allocation. A line skipped for size never occupies hundreds of MiB.
type searchLineReader struct {
	reader *bufio.Reader
	source io.ReaderAt
	offset int64
}

func newSearchLineReader(source io.ReaderAt, enc ...encoding.Encoding) *searchLineReader {
	var codec encoding.Encoding
	if len(enc) > 0 {
		codec = enc[0]
	}
	reader := bufio.NewReaderSize(searchInput(source, codec), 64*1024)
	if codec != nil {
		source = nil
	} // decoded offsets cannot be replayed with raw ReadAt.
	return &searchLineReader{reader: reader, source: source}
}

func (r *searchLineReader) read(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start := r.offset
	part, err := r.reader.ReadSlice('\n')
	r.offset += int64(len(part))
	if err != bufio.ErrBufferFull {
		return bytes.TrimSuffix(part, []byte{'\n'}), err
	}
	var decoded []byte
	if r.source == nil {
		decoded = append(decoded, part...)
	}
	for err == bufio.ErrBufferFull {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		part, err = r.reader.ReadSlice('\n')
		r.offset += int64(len(part))
		if r.source == nil {
			if r.offset-start <= maxSearchLineBytes {
				decoded = append(decoded, part...)
			} else {
				decoded = nil
			}
		}
	}
	if err != nil && err != io.EOF {
		return nil, err
	}
	size := r.offset - start
	if size > maxSearchLineBytes {
		return nil, errSkippedSearchLine
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.source == nil {
		return bytes.TrimSuffix(decoded, []byte{'\n'}), err
	}
	line := make([]byte, int(size))
	if _, readErr := r.source.ReadAt(line, start); readErr != nil {
		return nil, readErr
	}
	return bytes.TrimSuffix(line, []byte{'\n'}), err
}

type textScan struct {
	term                        *regexp.Regexp
	window, maxMatches, matches int
	emit                        func(TextRow) error
	skipped                     func(string)
}

func (s *textScan) file(ctx context.Context, root *os.Root, child string) error {
	f, err := openSearchFile(ctx, root, child)
	if err != nil {
		return err
	}
	defer f.Close()
	source, enc, err := searchSource(f)
	if err != nil {
		return err
	}
	text, err := isSearchText(ctx, searchInput(source, enc))
	if err != nil || !text {
		return err
	}
	file := filepath.ToSlash(child)
	reader := newSearchLineReader(source, enc)
	// A second cursor replays only previously unreported leading lines.
	// This permits arbitrary context windows without retaining the window
	// in memory. ReadAt does not move the primary scanner's file offset.
	leading := newSearchLineReader(source, enc)
	nextLeading, reported, trailing := 1, 0, 0
	for n := 1; ; n++ {
		line, err := reader.read(ctx)
		if errors.Is(err, errSkippedSearchLine) {
			if s.skipped != nil {
				s.skipped(file)
			} else {
				return ErrSearchLimit
			}
			if trailing > 0 {
				trailing--
				reported = n
			}
			continue
		}
		if err != nil && err != io.EOF {
			return err
		}
		if err == io.EOF && len(line) == 0 {
			break
		}
		if bytes.IndexByte(line, 0) >= 0 {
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
					prev, err := leading.read(ctx)
					if errors.Is(err, errSkippedSearchLine) {
						nextLeading++
						continue
					}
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
