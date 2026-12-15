//go:build linux || darwin || windows

package localfs

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// Rules are loaded only through the authorized directory handle. The separate
// tiers preserve ripgrep's precedence: rgignore > ignore > gitignore > exclude,
// including when a lower-priority file is located deeper in the tree.
type searchIgnore struct {
	parent *searchIgnore
	base   string
	git    bool
	rules  [4][]ignoreRule
}

type ignoreRule struct {
	glob                         string
	include, directory, anchored bool
}

func parseIgnoreRule(line string) (ignoreRule, bool) {
	line = strings.TrimSuffix(line, "\r")
	for strings.HasSuffix(line, " ") {
		n := 0
		for i := len(line) - 2; i >= 0 && line[i] == '\\'; i-- {
			n++
		}
		if n%2 != 0 {
			break
		}
		line = strings.TrimSuffix(line, " ")
	}
	if line == "" || strings.HasPrefix(line, "#") {
		return ignoreRule{}, false
	}
	r := ignoreRule{include: strings.HasPrefix(line, "!"), directory: strings.HasSuffix(line, "/")}
	if r.include {
		line = line[1:]
	}
	if r.directory {
		line = strings.TrimSuffix(line, "/")
	}
	r.anchored = strings.Contains(line, "/")
	line = strings.TrimPrefix(line, "/")
	// The pinned DC uses ripgrep ignore semantics, including brace
	// alternatives. Keep matching slash-based on all hosts.
	r.glob = line
	return r, r.glob != "" && doublestar.ValidatePattern(r.glob)
}

func loadSearchIgnore(ctx context.Context, root *os.Root, dir string, parent *searchIgnore) (*searchIgnore, error) {
	frame := &searchIgnore{parent: parent, base: dir, git: parent != nil && parent.git}
	if marker, err := root.Lstat(filepath.Join(dir, ".git")); err == nil && (marker.IsDir() || marker.Mode().IsRegular()) {
		frame.git = true
		if marker.IsDir() {
			if err := frame.load(ctx, root, filepath.Join(dir, ".git", "info", "exclude"), 0); err != nil {
				return nil, err
			}
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for i, name := range []string{".gitignore", ".ignore", ".rgignore"} {
		if i == 0 && !frame.git {
			continue
		}
		if err := frame.load(ctx, root, filepath.Join(dir, name), i+1); err != nil {
			return nil, err
		}
	}
	return frame, nil
}

func (f *searchIgnore) load(ctx context.Context, root *os.Root, name string, tier int) error {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// ripgrep does not follow symlinks to ignore files.
	if !info.Mode().IsRegular() {
		return nil
	}
	file, err := openSearchFile(ctx, root, name)
	if err != nil {
		return err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := readSearchLine(ctx, reader)
		if err != nil && err != io.EOF {
			return err
		}
		if rule, ok := parseIgnoreRule(string(line)); ok {
			f.rules[tier] = append(f.rules[tier], rule)
		}
		if err == io.EOF {
			return nil
		}
	}
}

func (f *searchIgnore) ignored(child string, isDir bool) bool {
	for tier := len(f.rules) - 1; tier >= 0; tier-- {
		for frame := f; frame != nil; frame = frame.parent {
			if len(frame.rules[tier]) == 0 {
				continue
			}
			relative, err := filepath.Rel(frame.base, child)
			if err != nil {
				continue
			}
			relative = filepath.ToSlash(relative)
			for i := len(frame.rules[tier]) - 1; i >= 0; i-- {
				rule := frame.rules[tier][i]
				if rule.directory && !isDir {
					continue
				}
				value := relative
				if !rule.anchored {
					value = filepath.Base(child)
				}
				if prefix, ok := strings.CutSuffix(rule.glob, "/**"); ok {
					if equal, _ := doublestar.Match(prefix, value); equal {
						continue
					}
				}
				if match, _ := doublestar.Match(rule.glob, value); match {
					return !rule.include
				}
			}
		}
	}
	return false
}
