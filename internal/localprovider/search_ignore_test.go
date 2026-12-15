//go:build linux || darwin || windows

package localprovider

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestREL018IgnoreDifferential(t *testing.T) {
	for _, backend := range []string{"native", "upstream"} {
		if backend == "upstream" && os.Getenv("CP_DC_ORACLE") != "1" {
			continue
		}
		t.Run(backend, func(t *testing.T) {
			var cs *mcp.ClientSession
			var root string
			if backend == "native" {
				cs, root = open(t, searchNames...)
			} else {
				cs, root = upstreamSession(t)
			}
			for name, data := range map[string]string{
				"repo/.git/info/exclude":                 "exclude.txt\n",
				"repo/.gitignore":                        "git-skip.txt\nblocked/\n/root-only.txt\n*.tmp\n!keep.tmp\n",
				"repo/.ignore":                           "ignore-skip.txt\n!git-skip.txt\n",
				"repo/.rgignore":                         "git-skip.txt\nrg-skip.txt\n",
				"repo/nested/.gitignore":                 "!git-skip.txt\n",
				"repo/nested/.ignore":                    "!ignore-skip.txt\n",
				"repo/nested/.rgignore":                  "!rg-skip.txt\n",
				"plain/.gitignore":                       "plain.txt\n",
				"edge/.ignore":                           "tree/**\n!tree/keep.txt\n\\#hash.txt\n\\!bang.txt\n{one,two}.txt\n# comment\n",
				"plain/.ignore":                          "skip.txt\n",
				"outer/.git/info/exclude":                "exclude-outer.txt\n",
				"outer/.gitignore":                       "gitignore-outer.txt\n",
				"outer/.ignore":                          "ignore-outer.txt\n",
				"outer/.rgignore":                        "rgignore-outer.txt\n",
				"outer/sub/.git/info/exclude":            "exclude-inner.txt\n",
				"outer/sub/.gitignore":                   "gitignore-inner.txt\n",
				"linked/.git":                            "gitdir: " + filepath.Join(root, "metadata", "worktrees", "linked") + "\n",
				"metadata/worktrees/linked/commondir":    "../..\n",
				"metadata/info/exclude":                  "exclude.txt\n",
				"metadata/worktrees/linked/info/exclude": "local.txt\n",
			} {
				seed(t, root, name, data)
			}
			for _, name := range []string{
				"repo/keep.txt", "repo/git-skip.txt", "repo/ignore-skip.txt", "repo/rg-skip.txt",
				"repo/exclude.txt", "repo/root-only.txt", "repo/nested/root-only.txt", "repo/nested/git-skip.txt",
				"repo/nested/ignore-skip.txt", "repo/nested/rg-skip.txt", "repo/blocked/keep.txt",
				"repo/a.tmp", "repo/keep.tmp", "plain/plain.txt", "plain/skip.txt",
				"edge/tree/keep.txt", "edge/tree/drop.txt", "edge/#hash.txt", "edge/!bang.txt", "edge/{one,two}.txt", "edge/one.txt",
				"outer/sub/exclude-outer.txt", "outer/sub/gitignore-outer.txt",
				"outer/sub/ignore-outer.txt", "outer/sub/rgignore-outer.txt",
				"outer/sub/exclude-inner.txt", "outer/sub/gitignore-inner.txt",
				"outer/sub/ignore-inner.txt", "outer/sub/rgignore-inner.txt",
				"linked/exclude.txt", "linked/local.txt", "linked/keep.txt",
			} {
				seed(t, root, name, "HIT\n")
			}
			for _, tc := range []struct {
				name, path, mode, pattern string
				options                   args
				want                      []string
			}{
				{"precedence", "repo", "content", "HIT", nil, []string{"repo/keep.tmp", "repo/keep.txt", "repo/nested/ignore-skip.txt", "repo/nested/rg-skip.txt", "repo/nested/root-only.txt"}},
				{"explicit-glob", "repo", "content", "HIT", args{"filePattern": "*.txt"}, []string{"repo/exclude.txt", "repo/git-skip.txt", "repo/ignore-skip.txt", "repo/keep.txt", "repo/nested/git-skip.txt", "repo/nested/ignore-skip.txt", "repo/nested/rg-skip.txt", "repo/nested/root-only.txt", "repo/rg-skip.txt", "repo/root-only.txt"}},
				{"negative-glob", "repo", "content", "HIT", args{"filePattern": "!keep.txt"}, []string{"repo/keep.tmp", "repo/nested/ignore-skip.txt", "repo/nested/rg-skip.txt", "repo/nested/root-only.txt"}},
				{"ancestor-rules", "repo/nested", "content", "HIT", nil, []string{"repo/nested/ignore-skip.txt", "repo/nested/rg-skip.txt", "repo/nested/root-only.txt"}},
				{"no-git", "plain", "content", "HIT", nil, []string{"plain/plain.txt"}},
				{"file-glob", "repo", "files", "*.txt", nil, []string{"repo/exclude.txt", "repo/git-skip.txt", "repo/ignore-skip.txt", "repo/keep.txt", "repo/nested/git-skip.txt", "repo/nested/ignore-skip.txt", "repo/nested/rg-skip.txt", "repo/nested/root-only.txt", "repo/rg-skip.txt", "repo/root-only.txt"}},
				{"ignore-glob-edges", "edge", "content", "HIT", nil, []string{"edge/{one,two}.txt", "edge/tree/keep.txt"}},
				{"nested-git", "outer", "content", "HIT", nil, []string{"outer/sub/exclude-outer.txt", "outer/sub/gitignore-outer.txt", "outer/sub/ignore-inner.txt", "outer/sub/rgignore-inner.txt"}},
				{"nested-git-direct", "outer/sub", "content", "HIT", nil, []string{"outer/sub/exclude-outer.txt", "outer/sub/gitignore-outer.txt", "outer/sub/ignore-inner.txt", "outer/sub/rgignore-inner.txt"}},
				{"linked-worktree", "linked", "content", "HIT", nil, []string{"linked/keep.txt", "linked/local.txt"}},
				{"explicit-file", "repo/git-skip.txt", "content", "HIT", nil, []string{"repo/git-skip.txt"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					a := args{"path": filepath.Join(root, filepath.FromSlash(tc.path)), "pattern": tc.pattern, "searchType": tc.mode, "contextLines": 0, "earlyTermination": false}
					for k, v := range tc.options {
						a[k] = v
					}
					initial := differentialCall(t, cs, "start_search", a)
					first, _, _ := strings.Cut(initial, "\n")
					m := header.FindStringSubmatch(first)
					if m == nil {
						t.Fatal(initial)
					}
					id := m[2]
					deadline := time.Now().Add(15 * time.Second)
					for {
						page := differentialCall(t, cs, "get_more_search_results", args{"sessionId": id, "offset": 0, "length": 100})
						if strings.Contains(page, "\nStatus: COMPLETED\n") {
							_, rows := splitPage(normalizeSearch(page, id, root))
							var got []string
							for _, row := range rows {
								row = strings.ReplaceAll(row, "\\", "/")
								if tc.mode == "files" {
									row = strings.TrimPrefix(row, "📁 ")
								} else {
									row = strings.TrimPrefix(row, "📄 ")
									row, _, _ = strings.Cut(row, ":1 - HIT")
								}
								got = append(got, row)
							}
							slices.Sort(got)
							want := slices.Clone(tc.want)
							slices.Sort(want)
							if !slices.Equal(got, want) {
								t.Fatalf("got %q want %q", got, want)
							}
							differentialCall(t, cs, "stop_search", args{"sessionId": id})
							return
						}
						if time.Now().After(deadline) {
							t.Fatal(page)
						}
						time.Sleep(50 * time.Millisecond)
					}
				})
			}
		})
	}
}
