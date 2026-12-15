//go:build linux && !android

// Package rel022 measures the granted local operations only. It has no runtime entry point.
package rel022_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

const (
	files      = 8
	fileBytes  = 128 * 64
	readHeader = "[Reading 128 lines from start (total: 128 lines, 0 remaining)]\n\n"
)

func sample(i int) string {
	line := fmt.Sprintf("%02d-", i) + strings.Repeat("x", 60) + "\n"
	hit := "needle" + strings.Repeat("y", 57) + "\n"
	return strings.Repeat(line, 64) + hit + strings.Repeat(line, 63)
}

func fixture(tb testing.TB) *dcgrant.Grant {
	tb.Helper()
	base, err := filepath.EvalSymlinks(tb.TempDir())
	if err != nil {
		tb.Fatal(err)
	}
	write := func(name, data string) string {
		tb.Helper()
		path := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			tb.Fatal(err)
		}
		return path
	}
	home := filepath.Join(base, "state", "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		tb.Fatal(err)
	}
	for i := range files {
		write(fmt.Sprintf("work/sample-%02d.txt", i), sample(i))
	}

	// Inert metadata satisfies the existing grant validator. No executable is needed.
	write("package/package.json", `{"name":"@wonderwhy-er/desktop-commander","version":"0.3.5"}`)
	cfg, err := json.Marshal(dc.Config{
		Node:               write("bin/node", ""),
		Entry:              write("package/dist/index.js", ""),
		StateDir:           filepath.Dir(home),
		AllowedDirectories: []string{filepath.Join(base, "work")},
		Tools:              []string{"read_file", "start_search"},
	})
	if err != nil {
		tb.Fatal(err)
	}
	g, err := dcgrant.Prepare(write("config.json", string(cfg)), home, write("protected/marker", "private"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() {
		if err := g.Close(); err != nil {
			tb.Error(err)
		}
	})
	return g
}

func query() localfs.TextQuery {
	return localfs.TextQuery{Pattern: "needle", ContextLines: new(0)}
}

func TestREL022Workload(t *testing.T) {
	g := fixture(t)
	if !slices.Equal(g.Tools, []string{"read_file", "start_search"}) {
		t.Fatalf("unexpected tools %v", g.Tools)
	}
	names, err := g.SearchFileNames(t.Context(), ".", localfs.FileQuery{Pattern: "*.txt"})
	if err != nil || len(names) != files {
		t.Fatalf("filename scan: %v, %v", names, err)
	}
	result, err := g.SearchText(t.Context(), ".", query())
	if err != nil || result.TotalMatches != files || len(result.Rows) != files {
		t.Fatalf("text scan: %d matches, %d rows, %v", result.TotalMatches, len(result.Rows), err)
	}
	slices.Sort(names)
	for i, name := range names {
		if name != fmt.Sprintf("sample-%02d.txt", i) {
			t.Fatalf("unexpected file %q", name)
		}
		text, err := g.ReadFile(t.Context(), name, 0, nil)
		want := readHeader + strings.TrimSuffix(sample(i), "\n")
		if err != nil || len(sample(i)) != fileBytes || text != want {
			t.Fatalf("wrong read for %s: %d bytes returned, %v", name, len(text), err)
		}
		if !slices.Contains(result.Rows, localfs.TextRow{File: name, Line: 65, Match: "needle"}) {
			t.Fatalf("missing line 65 in %s", name)
		}
	}
	t.Logf("%d files x %d bytes, %d names, %d matches, %d rows", files, fileBytes, len(names), result.TotalMatches, len(result.Rows))
}

func BenchmarkREL022(b *testing.B) {
	b.Run("ReadFile", func(b *testing.B) {
		g, ctx := fixture(b), b.Context()
		b.SetBytes(fileBytes)
		for b.Loop() {
			text, err := g.ReadFile(ctx, "sample-00.txt", 0, nil)
			if err != nil || len(text) != len(readHeader)+fileBytes-1 {
				b.Fatalf("read: %d bytes returned, %v", len(text), err)
			}
		}
	})
	b.Run("SearchFileNames", func(b *testing.B) {
		g, ctx := fixture(b), b.Context()
		for b.Loop() {
			names, err := g.SearchFileNames(ctx, ".", localfs.FileQuery{Pattern: "*.txt"})
			if err != nil || len(names) != files {
				b.Fatalf("filename scan: %d files, %v", len(names), err)
			}
		}
	})
	b.Run("SearchText", func(b *testing.B) {
		g, ctx, q := fixture(b), b.Context(), query()
		b.SetBytes(files * fileBytes)
		for b.Loop() {
			result, err := g.SearchText(ctx, ".", q)
			if err != nil || result.TotalMatches != files || len(result.Rows) != files {
				b.Fatalf("text scan: %d matches, %d rows, %v", result.TotalMatches, len(result.Rows), err)
			}
		}
	})
}
