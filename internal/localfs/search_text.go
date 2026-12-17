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
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/uichat-mira/cloudpiercer/internal/ripgrep"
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
func (r *Roots) CheckTextSearch(ctx context.Context, engine *ripgrep.Engine, dir string, q TextQuery) error {
	_, _, plan, err := r.textSearchPlan(dir, q)
	if err != nil {
		return err
	}
	return engine.Validate(ctx, textArgs(q, plan.window, 1)...)
}

type textPlan struct {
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
func (r *Roots) SearchText(ctx context.Context, engine *ripgrep.Engine, dir string, q TextQuery) (TextResults, error) {
	var result TextResults
	if err := r.CheckTextSearch(ctx, engine, dir, q); err != nil {
		return result, err
	}
	remaining := maxSearchOutput
	err := r.VisitText(ctx, engine, dir, q, func(row TextRow) error {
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

func (r *Roots) VisitText(ctx context.Context, engine *ripgrep.Engine, dir string, q TextQuery, emit func(TextRow) error, skipped ...func(string)) error {
	root, rel, plan, err := r.textSearchPlan(dir, q)
	if err != nil {
		return err
	}
	// A failed result publication is not a recoverable file read error:
	// abort rather than continuing to scan after a broken result store.
	var publishErr error
	scan := textScan{engine: engine, query: q, window: plan.window, maxMatches: q.MaxResults, emit: func(row TextRow) error {
		publishErr = emit(row)
		return publishErr
	}}
	if len(skipped) > 0 {
		scan.skipped = skipped[0]
	}
	defer scan.closePending()
	var firstReadErr error
	visible := searchVisibility{dirs: q.IncludeHidden, files: q.IncludeHidden || plan.positive}
	err = r.walkSearchTarget(ctx, root, rel, visible, func(relative, name string) int {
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
		err = scan.queue(ctx, root, child)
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
	if publishErr == nil && ctx.Err() == nil {
		flushErr := scan.flush(ctx)
		if !errors.Is(flushErr, errSearchSatisfied) {
			err = errors.Join(err, flushErr)
		}
	}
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

// DC skips JSON output lines longer than half V8's maximum string length.
// Its 64-bit limit is measured in UTF-16 units, not UTF-8 bytes. The same
// numeric ceiling bounds an individual raw ignore-rule line.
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

// Only fixed options and the pattern reach rg. Files are inherited handles
// opened through the grant, never caller-supplied host paths. The existing
// pinned walker owns directory selection.
func textArgs(q TextQuery, window, remaining int) []string {
	args := []string{"--json", "--line-number", "--threads=1", "--line-buffered", "--color=never", "--no-mmap"}
	if q.Literal {
		args = append(args, "-F")
	}
	if !q.CaseSensitive {
		args = append(args, "-i")
	}
	if window > 0 {
		args = append(args, "-C", strconv.Itoa(window))
	}
	if remaining > 0 {
		args = append(args, "-m", strconv.Itoa(remaining))
	}
	return append(args, "--", q.Pattern, "-")
}

type textScan struct {
	engine                      *ripgrep.Engine
	query                       TextQuery
	window, maxMatches, matches int
	emit                        func(TextRow) error
	skipped                     func(string)
	pending                     []searchFile
}

type rgText struct {
	Text  string
	Bytes []byte
}

func (t rgText) bytes() []byte {
	if t.Bytes != nil {
		return t.Bytes
	}
	return []byte(t.Text)
}

type rgEvent struct {
	Type string
	Data struct {
		LineNumber int `json:"line_number"`
		Path       rgText
		Lines      rgText
		Submatches []struct{ Match rgText }
	}
}

// A normal event fits the pipe's buffer. Spool large events into the leased
// generation rather than building a V8-sized string while deciding whether
// to skip it. Oversized events are drained; subsequent results remain usable.
func readRGLine(reader *bufio.Reader, engine *ripgrep.Engine) (data []byte, resultErr error) {
	part, err := reader.ReadSlice('\n')
	if err != bufio.ErrBufferFull {
		return part, err
	}
	spool, spoolErr := engine.TempFile()
	if spoolErr != nil {
		return nil, spoolErr
	}
	defer func() {
		if err := errors.Join(spool.Close(), os.Remove(spool.Name())); err != nil {
			data = nil
			resultErr = err
		}
	}()
	total, units := int64(0), int64(0)
	for {
		total += int64(len(part))
		// rg JSON is valid UTF-8. Count leading bytes, with supplementary
		// code points consuming two JS UTF-16 units. Continuations do not
		// count, even across chunks; exclude the record separator.
		for _, c := range part {
			if c == '\n' {
				continue
			}
			if c&0xc0 != 0x80 {
				units++
				if c&0xf8 == 0xf0 {
					units++
				}
			}
		}
		if units <= maxSearchLineBytes {
			if _, err := spool.Write(part); err != nil {
				return nil, err
			}
		}
		if err != bufio.ErrBufferFull {
			break
		}
		part, err = reader.ReadSlice('\n')
	}
	if err != nil && err != io.EOF {
		return nil, err
	}
	if units > maxSearchLineBytes {
		return nil, errSkippedSearchLine
	}
	data = make([]byte, int(total))
	if _, err := spool.ReadAt(data, 0); err != nil {
		return nil, err
	}
	return data, err
}

type searchFile struct {
	handle *os.File
	name   string
}

func (s *textScan) closePending() {
	for _, file := range s.pending {
		file.handle.Close()
	}
	s.pending = nil
}

func (s *textScan) queue(ctx context.Context, root *os.Root, child string) error {
	f, err := openSearchFile(ctx, root, child)
	if err != nil {
		return err
	}
	// Explicit rg inputs search binary data differently from a directory.
	// Retain the existing directory-level binary exclusion before passing
	// only authorized file handles to rg.
	source, enc, err := searchSource(f)
	if err != nil {
		f.Close()
		return err
	}
	text, err := isSearchText(ctx, searchInput(source, enc))
	if err != nil || !text {
		f.Close()
		return err
	}
	s.pending = append(s.pending, searchFile{handle: f, name: filepath.ToSlash(child)})
	if len(s.pending) >= searchBatchSize {
		return s.flush(ctx)
	}
	return nil
}

// The only filesystem inputs passed to rg are descriptors inherited from
// pinned os.Root operations. On Windows, ExtraFiles is unsupported, so
// stdin remains the native handle-based input for a batch of one.
func (s *textScan) command(ctx context.Context, remaining int) (*exec.Cmd, map[string]string) {
	args := textArgs(s.query, s.window, remaining)
	if len(s.pending) == 1 {
		cmd := s.engine.Command(ctx, args...)
		cmd.Stdin = s.pending[0].handle
		return cmd, map[string]string{"<stdin>": s.pending[0].name}
	}
	args = args[:len(args)-1]
	paths := make(map[string]string, len(s.pending))
	handles := make([]*os.File, 0, len(s.pending))
	for i, file := range s.pending {
		path := descriptorPrefix + strconv.Itoa(i+3)
		paths[path] = file.name
		args = append(args, path)
		handles = append(handles, file.handle)
	}
	cmd := s.engine.Command(ctx, args...)
	cmd.ExtraFiles = handles
	return cmd, paths
}

func (s *textScan) flush(ctx context.Context) error {
	if len(s.pending) == 0 {
		return nil
	}
	defer s.closePending()
	remaining := 0
	if s.maxMatches > 0 {
		remaining = s.maxMatches - s.matches
		if remaining <= 0 {
			return errSearchSatisfied
		}
	}
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd, paths := s.command(childCtx, remaining)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Always reap the child, even on a failed disk publication or stop.
	readErr := s.readEvents(ctx, paths, bufio.NewReaderSize(stdout, 64*1024))
	if readErr != nil {
		cancel()
	}
	waitErr := ripgrep.ExitError(cmd.Wait())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if readErr != nil {
		return readErr
	}
	if waitErr != nil {
		return waitErr
	}
	if s.maxMatches > 0 && s.matches >= s.maxMatches {
		return errSearchSatisfied
	}
	return nil
}

func (s *textScan) readEvents(ctx context.Context, paths map[string]string, reader *bufio.Reader) error {
	trailing := 0
	file := ""
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := readRGLine(reader, s.engine)
		if errors.Is(err, errSkippedSearchLine) {
			if s.skipped == nil {
				return ErrSearchLimit
			}
			if file == "" {
				return fs.ErrInvalid
			}
			s.skipped(file)
			continue
		}
		if err != nil && err != io.EOF {
			return err
		}
		if len(line) > 0 {
			var event rgEvent
			if err := json.Unmarshal(line, &event); err != nil {
				return err
			}
			switch event.Type {
			case "begin":
				if s.maxMatches > 0 && s.matches >= s.maxMatches {
					return errSearchSatisfied
				}
				file = paths[event.Data.Path.Text]
				if file == "" {
					return fs.ErrInvalid
				}
			case "end":
				if file == "" || file != paths[event.Data.Path.Text] {
					return fs.ErrInvalid
				}
				if s.maxMatches > 0 && s.matches >= s.maxMatches {
					return errSearchSatisfied
				}
				file = ""
				trailing = 0
			case "match", "context":
				if file == "" || file != paths[event.Data.Path.Text] {
					return fs.ErrInvalid
				}
				contextLine := event.Type == "context"
				value := event.Data.Lines.bytes()
				if !contextLine && len(event.Data.Submatches) > 0 {
					if m := event.Data.Submatches[0].Match.bytes(); len(m) > 0 {
						value = m
					}
				}
				row := TextRow{File: file, Line: event.Data.LineNumber, Match: searchPreview(value, contextLine), Context: contextLine}
				if s.maxMatches > 0 && s.matches >= s.maxMatches {
					if row.Line > trailing {
						return errSearchSatisfied
					}
					row.Context = true
				}
				if err := s.emit(row); err != nil {
					return err
				}
				if !row.Context {
					s.matches++
					trailing = row.Line + s.window
				}
				if s.maxMatches > 0 && s.matches >= s.maxMatches && row.Line >= trailing {
					return errSearchSatisfied
				}
			}
		}
		if err == io.EOF {
			return nil
		}
	}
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
