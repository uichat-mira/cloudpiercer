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

// The upstream test-search-long-lines.js and test-search-long-timeout.js
// workloads, using the same public SDK boundary on both providers.
// MIT: docs/evidence/rel016/LICENSE.
func TestREL018ExtremesDifferential(t *testing.T) {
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
			wait := func(input args, limit time.Duration) (string, []string) {
				t.Helper()
				deadline := time.Now().Add(limit)
				first, _, _ := strings.Cut(differentialCall(t, cs, "start_search", input), "\n")
				m := header.FindStringSubmatch(first)
				if m == nil {
					t.Fatal(first)
				}
				for {
					page := differentialCall(t, cs, "get_more_search_results", args{"sessionId": m[2], "offset": 0, "length": 100})
					if strings.Contains(page, "\nStatus: COMPLETED\n") {
						normalized := normalizeSearch(page, m[2], root)
						_, rows := splitPage(normalized)
						for i := range rows {
							rows[i] = strings.ReplaceAll(rows[i], "\\", "/")
						}
						slices.Sort(rows)
						return normalized, rows
					}
					if time.Now().After(deadline) {
						t.Fatal(page)
					}
					time.Sleep(25 * time.Millisecond)
				}
			}
			t.Run("exact-filename-default", func(t *testing.T) {
				seed(t, root, "names/report.json", "{}")
				seed(t, root, "names/notes.txt", "see report.json\n")
				page, rows := wait(args{"path": filepath.Join(root, "names"), "pattern": "report.json", "searchType": "files"}, 30*time.Second)
				if !slices.Equal(rows, []string{"📁 names/report.json"}) || !strings.HasSuffix(page, "✅ Search completed.") {
					t.Fatal(page)
				}
			})
			t.Run("long-pattern", func(t *testing.T) {
				term := strings.Repeat("a", 300)
				seed(t, root, "pattern.txt", term+"\n")
				page, rows := wait(args{"path": filepath.Join(root, "pattern.txt"), "pattern": term, "searchType": "content", "contextLines": 0}, 30*time.Second)
				if !slices.Equal(rows, []string{"📄 pattern.txt:1 - " + strings.Repeat("a", 100) + "..."}) || !strings.HasSuffix(page, "✅ Search completed.") {
					t.Fatal(page)
				}
				page, rows = wait(args{"path": root, "pattern": term, "searchType": "files", "earlyTermination": false}, 30*time.Second)
				if len(rows) != 0 || !strings.Contains(page, "Total results: 0 matches") || !strings.HasSuffix(page, "✅ Search completed.") {
					t.Fatal(page)
				}
			})
			t.Run("long-timeout", func(t *testing.T) {
				for i := 0; i < 50; i++ {
					seed(t, root, fmt.Sprintf("timeout/f%d.txt", i), strings.Repeat("abc\n", 20))
				}
				for _, limit := range []int64{3000000000, 2147483648} {
					page, _ := wait(args{"path": filepath.Join(root, "timeout"), "pattern": "abc", "searchType": "content", "contextLines": 0, "timeout_ms": limit}, 30*time.Second)
					if !strings.Contains(page, "Total results: 1000 matches") || !strings.HasSuffix(page, "✅ Search completed.") {
						t.Fatal(page)
					}
				}
			})
			t.Run("huge-line", func(t *testing.T) {
				if os.Getenv("CP_REL018_HEAVY") != "1" {
					t.Skip("opt-in upstream-size 257 MiB line fixture")
				}
				file := filepath.Join(root, "huge-line.json")
				f, err := os.Create(file)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.WriteString("{\"needle\":\""); err != nil {
					t.Fatal(err)
				}
				block := strings.Repeat("x", 1024*1024)
				for i := 0; i < 257; i++ {
					if _, err = f.WriteString(block); err != nil {
						t.Fatal(err)
					}
				}
				if _, err = f.WriteString("\"}\nan ordinary needle\n"); err != nil {
					t.Fatal(err)
				}
				if err = f.Close(); err != nil {
					t.Fatal(err)
				}
				page, rows := wait(args{"path": file, "pattern": "needle", "searchType": "content", "maxResults": 200}, 30*time.Second)
				if !slices.Equal(rows, []string{"📄 huge-line.json:2 - needle"}) || !strings.Contains(page, "Skipped a line over 256 MB in huge-line.json") || !strings.Contains(page, "Searching again gives the same result") || !strings.HasSuffix(page, "✅ Search completed.") {
					t.Fatal(page)
				}
			})
		})
	}
}
