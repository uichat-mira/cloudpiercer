//go:build linux || darwin || windows

// Port of DC v0.3.5 handleWriteFile and TextFileHandler.countLines.
// MIT © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package dcgrant

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"unicode/utf8"
)

// WriteFile distinguishes an omitted mode from an explicit rewrite.
func (g *Grant) WriteFile(ctx context.Context, path, content string, mode *string) (string, error) {
	if err := g.authorize(ctx, "write_file", path); err != nil {
		return "", err
	}
	if mode != nil && *mode != "append" && *mode != "rewrite" {
		return "", fs.ErrInvalid
	}
	if !utf8.ValidString(content) || strings.IndexByte(content, 0) >= 0 {
		return "", errors.ErrUnsupported
	}
	appendMode := mode != nil && *mode == "append"
	err := g.Files.StreamRegular(ctx, path, func(info fs.FileInfo, old io.Reader, out io.Writer) error {
		if mode == nil && info != nil && info.Size() > 0 {
			return fmt.Errorf("Write rejected to prevent accidental data loss: %s already exists with content (%d bytes), and no 'mode' was specified — the default mode 'rewrite' would REPLACE the entire file. Retry with an explicit mode: 'append' to add your content to the end of the existing file, or 'rewrite' to replace all existing content.", path, info.Size())
		}
		if old != nil {
			var dst io.Writer = io.Discard
			if appendMode {
				dst = out
			}
			if err := copyText(ctx, dst, old, info.Size()); err != nil {
				return err
			}
		}
		_, err := io.WriteString(out, content)
		return err
	})
	if err != nil {
		return "", localError(err)
	}
	action := "wrote to"
	if appendMode {
		action = "appended to"
	}
	_, count := lines(content)
	text := fmt.Sprintf("Successfully %s %s (%d lines) ", action, path, count)
	if count > 50 {
		text += fmt.Sprintf("✅ File written successfully! (%d lines)\n            \n💡 Performance tip: For optimal speed, consider chunking files into ≤30 line pieces in future operations.", count)
	}
	return text, nil
}

// Retain incomplete UTF-8 across blocks. A short source must never be published.
func copyText(ctx context.Context, dst io.Writer, src io.Reader, size int64) error {
	buf := make([]byte, 64<<10)
	carry := 0
	for size > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(src, buf[carry:carry+int(min(size, int64(len(buf)-carry)))])
		if err != nil {
			return err
		}
		size -= int64(n)
		block := buf[:carry+n]
		end := len(block)
		if size > 0 {
			start := end - 1
			for start > 0 && end-start < utf8.UTFMax && !utf8.RuneStart(block[start]) {
				start--
			}
			if !utf8.FullRune(block[start:]) {
				end = start
			}
		}
		if !utf8.Valid(block[:end]) || bytes.IndexByte(block[:end], 0) >= 0 {
			return errors.ErrUnsupported
		}
		if n, err := dst.Write(block[:end]); err != nil {
			return err
		} else if n != end {
			return io.ErrShortWrite
		}
		carry = copy(buf, block[end:])
	}
	return nil
}
