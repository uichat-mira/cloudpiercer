//go:build linux || darwin || windows

// Port of Desktop Commander v0.3.5 src/handlers/filesystem-handlers.ts
// (d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b). MIT, © 2024-2025 Eduard Ruzga
// and Desktop Commander Contributors. See docs/evidence/rel016/LICENSE.
package dcgrant

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

func (g *Grant) checkTool(ctx context.Context, tool string) error {
	if g == nil || g.Files == nil || !slices.Contains(g.Tools, tool) {
		return fs.ErrPermission
	}
	return ctx.Err()
}

func (g *Grant) authorize(ctx context.Context, tool, path string) error {
	if err := g.checkTool(ctx, tool); err != nil {
		return err
	}
	if path == "" || !utf8.ValidString(path) || strings.ContainsAny(path, "\x00\r\n") {
		return fs.ErrInvalid
	}
	if strings.Contains(path, "://") {
		return errors.ErrUnsupported
	}
	return nil
}

// Drop filesystem paths from errors, including paths assembled by os.Root.
func localError(err error) error {
	switch e := err.(type) {
	case *fs.PathError:
		return localError(e.Err)
	case *os.LinkError:
		return localError(e.Err)
	case interface{ Unwrap() []error }:
		all := e.Unwrap()
		clean := make([]error, len(all))
		for i, cause := range all {
			clean[i] = localError(cause)
		}
		return errors.Join(clean...)
	default:
		return err
	}
}

// CreateDirectory creates missing parents and accepts an existing directory.
func (g *Grant) CreateDirectory(ctx context.Context, path string) (string, error) {
	if err := g.authorize(ctx, "create_directory", path); err != nil {
		return "", err
	}
	if err := g.Files.MkdirAll(path); err != nil {
		return "", localError(err)
	}
	return "Successfully created directory " + path, nil
}

// ListDirectory returns DC's plain text. An omitted depth defaults to two.
func (g *Grant) ListDirectory(ctx context.Context, path string, depth *float64) (string, error) {
	if err := g.authorize(ctx, "list_directory", path); err != nil {
		return "", err
	}
	d := 2.0
	if depth != nil {
		d = *depth
	}
	text, err := g.Files.ListDirectory(ctx, path, d)
	return text, localError(err)
}

// GetFileInfo returns stat metadata only, without reading file contents.
func (g *Grant) GetFileInfo(ctx context.Context, path string) (string, error) {
	if err := g.authorize(ctx, "get_file_info", path); err != nil {
		return "", err
	}
	text, err := g.Files.FileInfo(path)
	return text, localError(err)
}
