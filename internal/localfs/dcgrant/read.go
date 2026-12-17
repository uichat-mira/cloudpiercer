//go:build linux || darwin || windows

// Desktop Commander v0.3.5 src/utils/files/text.ts and filesystem-handlers.ts.
// MIT © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// Source revision, fixtures and license in docs/evidence/rel016.
package dcgrant

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

const (
	maxTextFile  = 16 << 20
	maxPage      = 1 << 20
	defaultLines = 1000
)

// ReadFile uses a zero-based offset. Negative offsets select the tail and
// ignore length. A nil length uses the managed DC default.
func (g *Grant) ReadFile(ctx context.Context, path string, offset int, length *int) (string, error) {
	if err := g.authorize(ctx, "read_file", path); err != nil {
		return "", err
	}
	data, err := g.Files.ReadRegular(ctx, path, maxTextFile)
	if err != nil {
		return "", localError(err)
	}
	return page(data, offset, length)
}

func decodeText(data []byte) (string, error) {
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0xfe {
		if len(data)%2 != 0 {
			return "", errors.ErrUnsupported
		}
		var out strings.Builder
		for i := 2; i < len(data); i += 2 {
			r := rune(binary.LittleEndian.Uint16(data[i:]))
			if utf16.IsSurrogate(r) {
				i += 2
				if i >= len(data) {
					return "", errors.ErrUnsupported
				}
				r = utf16.DecodeRune(r, rune(binary.LittleEndian.Uint16(data[i:])))
				if r == utf8.RuneError {
					return "", errors.ErrUnsupported
				}
			}
			if r == 0 {
				return "", errors.ErrUnsupported
			}
			out.WriteRune(r)
		}
		return out.String(), nil
	}
	text := string(data)
	if !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 {
		return "", errors.ErrUnsupported
	}
	return text, nil
}

// Normalize separators only in the read view. Avoid a slice per line when a
// file consists mostly of empty lines.
func lines(text string) (string, int) {
	if text == "" {
		return "", 0
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.TrimSuffix(text, "\n")
	return text, 1 + strings.Count(text, "\n")
}

func page(data []byte, offset int, length *int) (string, error) {
	text, err := decodeText(data)
	if err != nil {
		return "", err
	}
	text, total := lines(text)
	start := min(offset, total)
	count := defaultLines
	if length != nil {
		count = max(0, *length)
	}
	if offset < 0 {
		start = max(0, total+offset)
		count = total - start
	}
	count = min(count, total-start)
	if count == 0 {
		text = ""
	} else {
		for range start {
			_, text, _ = strings.Cut(text, "\n")
		}
		if count < total-start {
			end := -1
			for range count {
				end += 1 + strings.IndexByte(text[end+1:], '\n')
			}
			text = text[:end]
		}
	}
	status := fmt.Sprintf("[Reading %d lines from start", count)
	if offset < 0 {
		status = fmt.Sprintf("[Reading last %d lines", count)
	} else if offset > 0 {
		status = fmt.Sprintf("[Reading %d lines from line %d", count, offset)
	}
	if len(data) < 10<<20 {
		status += fmt.Sprintf(" (total: %d lines", total)
		if offset >= 0 {
			status += fmt.Sprintf(", %d remaining", total-start-count)
		}
		status += ")"
	}
	if len(status)+3+len(text) > maxPage {
		return "", localfs.ErrFileLimit
	}
	return status + "]\n\n" + text, nil
}

// ReadMultipleFiles returns the summary first, then one text block per
// success in request order. The batch grant is independent of read_file.
func (g *Grant) ReadMultipleFiles(ctx context.Context, paths []string) ([]string, error) {
	const tool = "read_multiple_files"
	if err := g.checkTool(ctx, tool); err != nil {
		return nil, err
	}
	if len(paths) > 64 {
		return nil, localfs.ErrFileLimit
	}
	rawLeft, resultLeft := 32<<20, 2<<20
	blocks := []string{""}
	var summary []string
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(path) > 4096 {
			return nil, fs.ErrInvalid
		}
		var text string
		err := g.authorize(ctx, tool, path)
		if err == nil {
			var data []byte
			data, err = g.Files.ReadRegular(ctx, path, min(rawLeft, maxTextFile))
			if err == nil {
				rawLeft -= len(data)
				text, err = page(data, 0, nil)
			}
		}
		label := path + ": text/plain (text)"
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			switch {
			case errors.Is(err, fs.ErrNotExist):
				label = path + ": Error - ENOENT: no such file or directory"
			case errors.Is(err, localfs.ErrFileLimit):
				label = path + ": Error - " + localfs.ErrFileLimit.Error()
			default:
				label = fmt.Sprintf("Item %d: Error - unavailable", len(summary)+1)
			}
		} else {
			block := "\n--- " + path + " contents: ---\n" + text
			resultLeft -= len(block)
			blocks = append(blocks, block)
		}
		resultLeft -= len(label) + 1
		if resultLeft < 0 {
			return nil, localfs.ErrFileLimit
		}
		summary = append(summary, label)
	}
	blocks[0] = strings.Join(summary, "\n")
	return blocks, nil
}

func (g *Grant) ReadImage(ctx context.Context, path string) ([]byte, error) {
	if err := g.authorize(ctx, "read_file", path); err != nil {
		return nil, err
	}
	return g.Files.ReadRegular(ctx, path, maxTextFile)
}
