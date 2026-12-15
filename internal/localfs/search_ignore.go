//go:build linux || darwin || windows

package localfs

import (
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
	parent      *searchIgnore
	base        string
	git         bool
	gitBoundary bool
	rules       [4][]ignoreRule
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
		frame.git, frame.gitBoundary = true, true
		gitDir := filepath.Join(dir, ".git")
		if !marker.IsDir() {
			gitDir, err = worktreeCommonDir(ctx, root, gitDir)
			if err != nil {
				return nil, err
			}
		}
		if gitDir != "" {
			if err := frame.load(ctx, root, filepath.Join(gitDir, "info", "exclude"), 0); err != nil {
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

// A linked worktree uses the common repository's info/exclude. Read
// metadata only through the same pinned authorization root. The pinned
// ripgrep release follows absolute gitdir pointers with a commondir;
// relative gitdir pointers do not supply exclude rules.
func worktreeCommonDir(ctx context.Context, root *os.Root, marker string) (string, error) {
	text, err := gitPointer(ctx, root, marker)
	if err != nil {
		return "", err
	}
	target, ok := strings.CutPrefix(text, "gitdir:")
	target = strings.TrimSpace(target)
	if !ok || !filepath.IsAbs(target) {
		return "", nil
	}
	gitDir, err := filepath.Rel(root.Name(), target)
	if err != nil || !filepath.IsLocal(gitDir) {
		return "", nil
	}
	common, err := gitPointer(ctx, root, filepath.Join(gitDir, "commondir"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil || common == "" {
		return "", err
	}
	if filepath.IsAbs(common) {
		common, err = filepath.Rel(root.Name(), common)
		if err != nil {
			return "", nil
		}
	} else {
		common = filepath.Join(gitDir, common)
	}
	if !filepath.IsLocal(common) {
		return "", nil
	}
	return common, nil
}

func gitPointer(ctx context.Context, root *os.Root, name string) (string, error) {
	f, err := openSearchFile(ctx, root, name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	// A Git pointer is one filesystem path, not a repository content file.
	// This bound exceeds the supported platforms' path lengths.
	const maxPointer = 64 << 10
	b, err := io.ReadAll(io.LimitReader(f, maxPointer+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxPointer {
		return "", nil
	}
	return strings.TrimSpace(string(b)), ctx.Err()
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
	reader := newSearchLineReader(file)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := reader.read(ctx)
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
			// Git ignore/exclude do not cross the nearest repository
			// boundary; independent .ignore/.rgignore still inherit.
			if tier <= 1 && frame.gitBoundary {
				break
			}
		}
	}
	return false
}
