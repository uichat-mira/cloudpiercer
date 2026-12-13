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
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

// WriteFile distinguishes an omitted mode from an explicit rewrite.
func (g *Grant) WriteFile(ctx context.Context, path, content string, mode *string) (string, error) {
	if err := g.authorize(ctx, "write_file", path); err != nil {
		return "", err
	}
	if mode != nil && *mode != "append" && *mode != "rewrite" {
		return "", fs.ErrInvalid
	}
	if len(content) > 1<<20 {
		return "", localfs.ErrFileLimit
	}
	if !utf8.ValidString(content) || strings.IndexByte(content, 0) >= 0 {
		return "", errors.ErrUnsupported
	}
	appendMode := mode != nil && *mode == "append"
	err := g.Files.UpdateRegular(ctx, path, maxTextFile, func(info fs.FileInfo, old []byte) ([]byte, error) {
		if mode == nil && info != nil && info.Size() > 0 {
			return nil, fmt.Errorf("Write rejected to prevent accidental data loss: %s already exists with content (%d bytes), and no 'mode' was specified — the default mode 'rewrite' would REPLACE the entire file. Retry with an explicit mode: 'append' to add your content to the end of the existing file, or 'rewrite' to replace all existing content.", path, info.Size())
		}
		if !utf8.Valid(old) || bytes.IndexByte(old, 0) >= 0 {
			return nil, errors.ErrUnsupported
		}
		if appendMode {
			if len(old)+len(content) > maxTextFile {
				return nil, localfs.ErrFileLimit
			}
			return append(old, content...), nil
		}
		return []byte(content), nil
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
