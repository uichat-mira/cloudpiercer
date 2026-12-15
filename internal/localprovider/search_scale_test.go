//go:build linux || darwin || windows

package localprovider

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Real DC stdio and the local Go MCP see the same large inputs.
// This is deliberately larger than every former scan budget.
func TestREL018ScaleDifferential(t *testing.T) {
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
			filler := strings.Repeat(strings.Repeat("a", 127)+"\n", 256)
			for i := 0; i < 300; i++ {
				data := filler
				if i == 299 {
					data += "TARGET\n"
				}
				seed(t, root, fmt.Sprintf("many/%03d.txt", i), data)
			}
			// >2 MiB, with the only match beyond the previous 1 MiB cap.
			seed(t, root, "big.txt", strings.Repeat(strings.Repeat("b", 127)+"\n", 17000)+"TARGET\n")
			// A multibyte rune crossing the 64 KiB read boundary, and a long line.
			seed(t, root, "wide.txt", strings.Repeat("x", 65535)+"界TARGET\n")
			seed(t, root, "context.txt", "one\ntwo\nthree\nfour\nfive\nsix\nseven\nHIT\nHIT\nHIT\nend\n")
			for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
				seed(t, root, "names/"+name, "")
			}
			type sample struct {
				name, path, pattern, kind string
				options                   args
				want                      []string
				count                     int
				end                       string
			}
			cases := []sample{
				{"many-files", "many", "TARGET", "content", args{"contextLines": 0}, []string{"📄 many/299.txt:257 - TARGET"}, 1, "✅ Search completed."},
				{"large-file", "big.txt", "TARGET", "content", args{"contextLines": 0}, []string{"📄 big.txt:17001 - TARGET"}, 1, "✅ Search completed."},
				{"utf8-boundary", "wide.txt", "界TARGET", "content", args{"contextLines": 0}, []string{"📄 wide.txt:1 - 界TARGET"}, 1, "✅ Search completed."},
				{"context-seven", "context.txt", "HIT", "content", args{"contextLines": 7, "maxResults": 1}, []string{"   context.txt:1 · one", "   context.txt:2 · two", "   context.txt:3 · three", "   context.txt:4 · four", "   context.txt:5 · five", "   context.txt:6 · six", "   context.txt:7 · seven", "📄 context.txt:8 - HIT", "   context.txt:9 · HIT", "   context.txt:10 · HIT", "   context.txt:11 · end"}, 1, "Stopped at maxResults (1): there may be more."},
				{"unlimited", "context.txt", "HIT", "content", args{"contextLines": 0, "maxResults": 0}, []string{"📄 context.txt:8 - HIT", "📄 context.txt:9 - HIT", "📄 context.txt:10 - HIT"}, 3, "✅ Search completed."},
				{"file-cap", "names", "*.txt", "files", args{"maxResults": 2, "earlyTermination": false}, nil, 2, "Stopped at maxResults (2): there may be more."},
				{"file-unlimited", "names", "*.txt", "files", args{"maxResults": 0, "earlyTermination": false}, []string{"📁 names/a.txt", "📁 names/b.txt", "📁 names/c.txt"}, 3, "✅ Search completed."},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					a := args{"path": filepath.Join(root, filepath.FromSlash(tc.path)), "pattern": tc.pattern, "searchType": tc.kind}
					for k, v := range tc.options {
						a[k] = v
					}
					started := time.Now()
					initial := differentialCall(t, cs, "start_search", a)
					first, _, _ := strings.Cut(initial, "\n")
					m := header.FindStringSubmatch(first)
					if m == nil {
						t.Fatal(initial)
					}
					id := m[2]
					deadline := time.Now().Add(20 * time.Second)
					for {
						page := differentialCall(t, cs, "get_more_search_results", args{"sessionId": id, "offset": 0, "length": 100})
						if strings.Contains(page, "\nStatus: COMPLETED\n") {
							normalized := normalizeSearch(page, id, root)
							meta, rows := splitPage(normalized)
							for i := range rows {
								rows[i] = strings.ReplaceAll(rows[i], "\\", "/")
							}
							if !strings.Contains(meta, fmt.Sprintf("Total results: %d match", tc.count)) || !strings.HasSuffix(page, tc.end) {
								t.Fatal(page)
							}
							if tc.want != nil {
								want := slices.Clone(tc.want)
								slices.Sort(want)
								slices.Sort(rows)
								if !slices.Equal(rows, want) {
									t.Fatalf("rows %q want %q", rows, want)
								}
							} else {
								all := []string{"📁 names/a.txt", "📁 names/b.txt", "📁 names/c.txt"}
								if len(rows) != tc.count || rows[0] == rows[1] || !slices.Contains(all, rows[0]) || !slices.Contains(all, rows[1]) {
									t.Fatal(rows)
								}
							}
							t.Logf("matches=%d rows=%d elapsed=%s end=%s", tc.count, len(rows), time.Since(started), tc.end)
							differentialCall(t, cs, "stop_search", args{"sessionId": id})
							break
						}
						if time.Now().After(deadline) {
							t.Fatal("not completed", page)
						}
						time.Sleep(20 * time.Millisecond)
					}
				})
			}
		})
	}
}
