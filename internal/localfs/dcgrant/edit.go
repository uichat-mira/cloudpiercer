//go:build linux || darwin

// Port of Desktop Commander v0.3.5 src/tools/edit.ts and lineEndingHandler.ts.
// MIT © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE and docs/evidence/rel017/README.md.
package dcgrant

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

// EditResult distinguishes a committed preview from a refusal. NeedsFuzzy
// means no exact match was found and no similarity search was performed.
type EditResult struct {
	Text         string
	Replacements int
	NeedsFuzzy   bool
}

var errNoEdit = errors.New("no exact edit to publish")

// EditBlockExact edits an existing private UTF-8 file under the edit_block
// grant. A nil count defaults to one. Only a positive Replacements indicates
// a committed edit. There is no structured document or UI dispatch here.
func (g *Grant) EditBlockExact(ctx context.Context, path, old, replacement string, expected *float64) (EditResult, error) {
	return g.editBlock(ctx, path, old, replacement, expected, false)
}

// EditBlock adds a read-only suggestion on an exact miss. A suggestion
// never counts as a replacement, even when the reported score rounds to 100%.
func (g *Grant) EditBlock(ctx context.Context, path, old, replacement string, expected *float64) (EditResult, error) {
	return g.editBlock(ctx, path, old, replacement, expected, true)
}

func (g *Grant) editBlock(ctx context.Context, path, old, replacement string, expected *float64, suggest bool) (EditResult, error) {
	if err := g.authorize(ctx, "edit_block", path); err != nil {
		return EditResult{}, err
	}
	switch strings.ToLower(filepath.Ext(filepath.Clean(path))) {
	case ".docx", ".pdf", ".xls", ".xlsx", ".xlsm", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return EditResult{}, errors.ErrUnsupported
	}
	want := 1.0
	if expected != nil {
		want = *expected
	}
	if old == "" || math.IsNaN(want) || math.IsInf(want, 0) {
		return EditResult{}, fs.ErrInvalid
	}
	for _, s := range []string{old, replacement} {
		if len(s) > maxPage {
			return EditResult{}, localfs.ErrFileLimit
		}
		if !utf8.ValidString(s) || strings.IndexByte(s, 0) >= 0 {
			return EditResult{}, errors.ErrUnsupported
		}
	}

	var result EditResult
	var snapshot []byte
	err := g.Files.UpdateRegular(ctx, path, maxTextFile, func(info fs.FileInfo, data []byte) ([]byte, error) {
		if info == nil {
			return nil, fs.ErrNotExist
		}
		// UpdateRegular creates a new inode with mode 0600. Do not silently
		// remove execute or sharing bits while the file layer lacks mode copy.
		if info.Mode() != 0600 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return nil, errors.ErrUnsupported
		}
		next, r, err := exactEdit(data, path, old, replacement, want)
		result = r
		if suggest && r.NeedsFuzzy {
			snapshot = data
		}
		return next, err
	})
	if err != nil && err != errNoEdit {
		return EditResult{}, localError(err)
	}
	// Search the same snapshot outside the mutation lock. errNoEdit has
	// already prevented staging, and this path has no write callback.
	if suggest && result.NeedsFuzzy {
		text, err := fuzzyAdvice(ctx, path, snapshot, old)
		return EditResult{Text: text}, err
	}
	return result, nil
}

func exactEdit(data []byte, path, old, replacement string, want float64) ([]byte, EditResult, error) {
	// Only normalize the operands. The first separator wins, even in mixed files.
	ending := "\n"
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 && data[i] == '\r' {
		ending = "\r"
		if i+1 < len(data) && data[i+1] == '\n' {
			ending = "\r\n"
		}
	}
	normalize := func(s string) []byte {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
		return []byte(strings.ReplaceAll(s, "\n", ending))
	}
	search := normalize(old)
	// Count and ReplaceAll both advance by the entire match.
	count := bytes.Count(data, search)
	if count == 0 {
		return nil, EditResult{Text: "Search content not found in " + path + ".", NeedsFuzzy: true}, errNoEdit
	}
	if float64(count) != want {
		// Preserve the original spelling and spacing in the handler response.
		text := fmt.Sprintf("Expected %s occurrences but found %d in %s. "+
			"Double check and make sure you understand all occurencies and if you want to replace all %d occurrences, set expected_replacements to %d. "+
			"If there are many occurrancies and you want to change some of them and keep the rest. Do it one by one, by adding more lines around each occurrence."+
			"If you want to replace a specific occurrence, make your search string more unique by adding more lines around search string.",
			strconv.FormatFloat(want, 'f', -1, 64), count, path, count, count)
		return nil, EditResult{Text: text}, errNoEdit
	}

	insert := normalize(replacement)
	if int64(len(data))+int64(count)*int64(len(insert)-len(search)) > maxTextFile {
		return nil, EditResult{}, localfs.ErrFileLimit
	}
	first := bytes.Index(data, search)
	next := bytes.ReplaceAll(data, search, insert)
	preview, err := editPreview(next, first, 1+strings.Count(replacement, "\n"))
	if err != nil {
		return nil, EditResult{}, err
	}
	return next, EditResult{Text: preview, Replacements: count}, nil
}

// DC counts LF only, including a trailing empty line. Slice the original
// bytes without building a list of every line or using the read page view.
func editPreview(data []byte, first, changedLines int) (string, error) {
	const contextLines = 10
	total := bytes.Count(data, []byte("\n")) + 1
	line := bytes.Count(data[:first], []byte("\n"))
	start := max(0, line-contextLines)
	end := min(total, line+changedLines+contextLines)
	from := "start"
	if start > 0 {
		from = fmt.Sprintf("line %d", start)
	}
	status := fmt.Sprintf("[Reading %d lines from %s (total: %d lines, %d remaining)]\n\n", end-start, from, total, total-end)

	left := first
	for range line - start {
		left = bytes.LastIndexByte(data[:left], '\n')
	}
	left = bytes.LastIndexByte(data[:left], '\n') + 1
	right := len(data)
	if end < total {
		right = first
		for range end - line {
			right += bytes.IndexByte(data[right:], '\n') + 1
		}
		right--
	}
	if len(status)+right-left > maxPage {
		return "", localfs.ErrFileLimit
	}
	return status + string(data[left:right]), nil
}
