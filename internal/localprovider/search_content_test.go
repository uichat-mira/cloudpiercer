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

// Exercise the same concrete fixtures via the public SDK and real DC.
func TestREL018ContentDifferential(t *testing.T) {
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
				"scope/sub/a.txt":    "Needle1\nneedle2\nliteral a.b\nliteral aXb\n",
				"scope/sub/keep.md":  "Needle3\n",
				"scope/sub/skip.txt": "Needle4\n",
				"scope/long.txt":     strings.Repeat("a", 10000) + "LONGTOKEN" + strings.Repeat("b", 10000) + "\n",
				"scope/binary.bin":   "\x00LONGTOKEN\xff",
			} {
				seed(t, root, name, data)
			}
			for _, tc := range []struct {
				name, path, pattern string
				options             args
				want                []string
			}{
				{"regex", "scope/sub", "needle[12]", nil, []string{"📄 scope/sub/a.txt:1 - Needle1", "📄 scope/sub/a.txt:2 - needle2"}},
				{"case-sensitive", "scope/sub", "Needle[12]", args{"ignoreCase": false}, []string{"📄 scope/sub/a.txt:1 - Needle1"}},
				{"literal", "scope/sub", "a.b", args{"literalSearch": true}, []string{"📄 scope/sub/a.txt:3 - a.b"}},
				{"alternatives", "scope/sub", "Needle[0-9]", args{"filePattern": "*.txt|*.md|!skip*"}, []string{"📄 scope/sub/a.txt:1 - Needle1", "📄 scope/sub/a.txt:2 - needle2", "📄 scope/sub/keep.md:1 - Needle3"}},
				{"recursive-glob", "scope", "Needle[0-9]", args{"filePattern": "**/keep.md"}, []string{"📄 scope/sub/keep.md:1 - Needle3"}},
				{"single-file", "scope/sub/a.txt", "needle", nil, []string{"📄 scope/sub/a.txt:1 - Needle", "📄 scope/sub/a.txt:2 - needle"}},
				{"long-line-and-binary", "scope", "LONGTOKEN", nil, []string{"📄 scope/long.txt:1 - LONGTOKEN"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					a := args{"path": filepath.Join(root, filepath.FromSlash(tc.path)), "pattern": tc.pattern, "searchType": "content", "contextLines": 0}
					for k, v := range tc.options {
						a[k] = v
					}
					initial := differentialCall(t, cs, "start_search", a)
					first, _, _ := strings.Cut(initial, "\n")
					m := header.FindStringSubmatch(first)
					if m == nil {
						t.Fatal("missing ID", initial)
					}
					id := m[2]
					deadline := time.Now().Add(15 * time.Second)
					for {
						page := differentialCall(t, cs, "get_more_search_results", args{"sessionId": id, "offset": 0, "length": 20})
						if strings.Contains(page, "\nStatus: COMPLETED\n") {
							_, rows := splitPage(normalizeSearch(page, id, root))
							// Windows paths use native separators in the original provider.
							for i := range rows {
								rows[i] = strings.ReplaceAll(rows[i], "\\", "/")
							}
							slices.Sort(rows)
							want := slices.Clone(tc.want)
							slices.Sort(want)
							if !slices.Equal(rows, want) {
								t.Fatalf("rows got %q want %q; %s", rows, want, page)
							}
							t.Logf("%d matching rows", len(rows))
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
