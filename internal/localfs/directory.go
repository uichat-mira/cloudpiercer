//go:build linux || darwin || windows

// Port of Desktop Commander v0.3.5 src/tools/filesystem.ts (createDirectory,
// listDirectory, getFileInfo), d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package localfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// MkdirAll uses the selected grant for every component, including new parents.
func (r *Roots) MkdirAll(name string) error {
	root, rel, err := r.locate(name)
	if err != nil {
		return err
	}
	return root.MkdirAll(rel, 0700)
}

const (
	maxNested = 100 // DC's per-directory display limit below the first level.
	// Local per-call bounds also apply to hidden entries and very wide trees.
	maxDepth   = 64
	maxEntries = 16384
	maxText    = 1 << 20
)

var errListLimit = errors.New("directory listing exceeds local limit")

type listing struct {
	roots     *Roots
	root      *os.Root
	remaining int
	text      strings.Builder
}

func (l *listing) line(s string) error {
	size := l.text.Len() + len(s)
	if l.text.Len() != 0 {
		size++ // separator
	}
	if size > maxText {
		return errListLimit
	}
	if l.text.Len() != 0 {
		l.text.WriteByte('\n')
	}
	l.text.WriteString(s)
	return nil
}

// ListDirectory stays on one grant even while walking subdirectories.
// Display names never select another root.
func (r *Roots) ListDirectory(ctx context.Context, name string, depth float64) (string, error) {
	root, rel, err := r.locate(name)
	if err != nil {
		return "", err
	}
	if math.IsNaN(depth) || math.IsInf(depth, 0) || depth > maxDepth {
		return "", fs.ErrInvalid
	}
	l := listing{roots: r, root: root, remaining: maxEntries}
	info, err := root.Stat(rel)
	if err != nil {
		if depth <= 0 && errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		if err := l.failure(filepath.Base(rel), err); err != nil {
			return "", err
		}
		return l.text.String(), nil
	}
	if info.Mode().IsRegular() {
		return "[FILE] " + filepath.Base(rel), nil
	}
	if !info.IsDir() {
		return "", errors.ErrUnsupported
	}
	if depth <= 0 {
		return "", nil
	}
	if err := l.walk(ctx, rel, "", int(math.Ceil(depth))); err != nil {
		return "", err
	}
	return l.text.String(), nil
}

func (l *listing) read(ctx context.Context, rel string) ([]string, error) {
	dir, err := l.root.OpenFile(rel, dirFlags, 0)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var names []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := dir.Readdirnames(128)
		l.remaining -= len(batch)
		if l.remaining < 0 {
			return nil, errListLimit
		}
		names = append(names, batch...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(names)
	return names, nil
}

func (l *listing) failure(display string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return l.line("[NOT_FOUND] " + display + " — path does not exist")
	case errors.Is(err, fs.ErrPermission):
		return l.line("[DENIED] " + display + " — not accessible (permission denied, cloud-only file, or Full Disk Access not granted)")
	default:
		return err
	}
}

func (l *listing) walk(ctx context.Context, rel, display string, depth int) error {
	names, err := l.read(ctx, rel)
	if err != nil {
		if display == "" {
			display = filepath.Base(rel)
		}
		return l.failure(display, err)
	}
	total := len(names)
	if display != "" && total > maxNested {
		names = names[:maxNested]
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !utf8.ValidString(name) || strings.ContainsAny(name, "\r\n") {
			return errors.ErrUnsupported
		}
		path, label := filepath.Join(rel, name), filepath.Join(display, name)
		info, err := l.root.Stat(path)
		if err == nil && l.roots.isPrivate(info) {
			continue
		}
		if err != nil {
			if err := l.failure(label, err); err != nil {
				return err
			}
			continue
		}
		switch {
		case info.IsDir():
			if err := l.line("[DIR] " + label); err != nil {
				return err
			}
			if depth > 1 {
				if err := l.walk(ctx, path, label, depth-1); err != nil {
					return err
				}
			}
		case info.Mode().IsRegular():
			if err := l.line("[FILE] " + label); err != nil {
				return err
			}
		default:
			return errors.ErrUnsupported
		}
	}
	if total > len(names) {
		return l.line(fmt.Sprintf("[WARNING] %s: %d items hidden (showing first %d of %d total)", display, total-maxNested, maxNested, total))
	}
	return nil
}

// FileInfo uses DC's stat fallback. "text" is its regular-file default,
// not a content classification. No handler is selected by extension.
func (r *Roots) FileInfo(name string) (string, error) {
	root, rel, err := r.locate(name)
	if err != nil {
		return "", err
	}
	info, created, accessed, err := metadata(root, rel)
	if err != nil {
		return "", err
	}
	kind := "text"
	if info.IsDir() {
		kind = "directory"
	} else if !info.Mode().IsRegular() {
		return "", errors.ErrUnsupported
	}
	date := func(t time.Time) string {
		if t.IsZero() {
			return "null"
		}
		return t.UTC().Format(`"2006-01-02T15:04:05.000Z"`)
	}
	return fmt.Sprintf("size: %d\ncreated: %s\nmodified: %s\naccessed: %s\nisDirectory: %t\nisFile: %t\npermissions: %03o\nfileType: %s",
		info.Size(), date(created), date(info.ModTime()), date(accessed), info.IsDir(), info.Mode().IsRegular(), info.Mode().Perm(), kind), nil
}
