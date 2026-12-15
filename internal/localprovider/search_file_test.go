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

// Reuse the fixtures and expected matches of DC v0.3.5
// test-search-files-literal.js and test-search-files-file-pattern.js.
// MIT: docs/evidence/rel016/LICENSE.
func TestREL018FileDifferential(t *testing.T) {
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
			for _, name := range []string{"report[1].txt", "report1.txt", "sub/report[1].txt", "notes{a}.md", "notesa.md", "auth.ts", "auth.md", "other.ts", "sub/auth.ts", "sub/auth.md", "sub/login.ts", ".hidden-dir/auth.ts", ".hidden-auth.ts", "sub/文字.txt"} {
				seed(t, root, name, "x")
			}
			for _, tc := range []struct {
				name, path, pattern string
				options             args
				want                []string
			}{
				{"literal-exact", ".", "report[1].txt", args{"literalSearch": true}, []string{"report[1].txt", "sub/report[1].txt"}},
				{"literal-substring", ".", "rt[1]", args{"literalSearch": true}, []string{"report[1].txt", "sub/report[1].txt"}},
				{"literal-braces", ".", "{a}", args{"literalSearch": true}, []string{"notes{a}.md"}},
				{"glob-class", ".", "report[1].txt", nil, []string{"report1.txt"}},
				{"glob-braces", ".", "notes{a,b}.md", nil, []string{"notesa.md"}},
				{"include", ".", "auth", args{"filePattern": "*.ts"}, []string{".hidden-auth.ts", "auth.ts", "sub/auth.ts"}},
				{"exclude", ".", "auth", args{"filePattern": "!*.md"}, []string{".hidden-auth.ts", "auth.ts", "sub/auth.ts"}},
				{"subpath-filter", ".", "auth", args{"filePattern": "sub/*"}, []string{"sub/auth.md", "sub/auth.ts"}},
				{"alternatives", ".", "auth", args{"filePattern": "*.md|*.txt"}, []string{"auth.md", "sub/auth.md"}},
				{"brace-filter", ".", "auth", args{"filePattern": "*.{md,txt}"}, []string{"auth.md", "sub/auth.md"}},
				{"glob-and-filter", ".", "*.ts", args{"filePattern": "sub/*"}, []string{"sub/auth.ts", "sub/login.ts"}},
				{"case-insensitive", ".", "auth", args{"filePattern": "*.TS"}, []string{".hidden-auth.ts", "auth.ts", "sub/auth.ts"}},
				{"case-sensitive", ".", "auth", args{"filePattern": "*.TS", "ignoreCase": false}, nil},
				{"no-filter", ".", "auth", nil, []string{".hidden-auth.ts", "auth.md", "auth.ts", "sub/auth.md", "sub/auth.ts"}},
				{"hidden", ".", "auth", args{"filePattern": "*.ts", "includeHidden": true}, []string{".hidden-auth.ts", ".hidden-dir/auth.ts", "auth.ts", "sub/auth.ts"}},
				{"subdir", "sub", "auth", args{"filePattern": "*.ts"}, []string{"sub/auth.ts"}},
				{"unicode", "sub", "文字", nil, []string{"sub/文字.txt"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					a := args{"path": filepath.Join(root, filepath.FromSlash(tc.path)), "pattern": tc.pattern, "searchType": "files", "earlyTermination": false}
					for k, v := range tc.options {
						a[k] = v
					}
					initial := differentialCall(t, cs, "start_search", a)
					first, _, _ := strings.Cut(initial, "\n")
					m := header.FindStringSubmatch(first)
					if m == nil || m[1] != "file" {
						t.Fatal("missing ID", initial)
					}
					id := m[2]
					deadline := time.Now().Add(15 * time.Second)
					for {
						page := differentialCall(t, cs, "get_more_search_results", args{"sessionId": id, "offset": 0, "length": 100})
						if strings.Contains(page, "\nStatus: COMPLETED\n") {
							_, rows := splitPage(normalizeSearch(page, id, root))
							var got []string
							for _, row := range rows {
								p, ok := strings.CutPrefix(row, "📁 ")
								if !ok {
									t.Fatal("invalid file row", row)
								}
								got = append(got, strings.ReplaceAll(p, "\\", "/"))
							}
							slices.Sort(got)
							want := slices.Clone(tc.want)
							slices.Sort(want)
							if !slices.Equal(got, want) {
								t.Fatalf("files got %q want %q", got, want)
							}
							t.Logf("%d matching files", len(got))
							differentialCall(t, cs, "stop_search", args{"sessionId": id})
							break
						}
						if time.Now().After(deadline) {
							t.Fatal("search did not finish", page)
						}
						time.Sleep(50 * time.Millisecond)
					}
				})
			}
		})
	}
}
