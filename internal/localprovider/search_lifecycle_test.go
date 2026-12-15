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

func TestREL018LifecycleDifferential(t *testing.T) {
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
			const many = 200000
			// Each row has a stable unique line number. Enough actual output to
			// observe an in-progress page and stop, rather than mock the scanner.
			seed(t, root, "many.txt", strings.Repeat("HIT\n", many))
			seed(t, root, "context.txt", strings.Repeat("before\n", 1500)+"MATCH\n"+strings.Repeat("after\n", 1500))
			begin := func(file, pattern string, options args) string {
				t.Helper()
				a := args{"path": filepath.Join(root, file), "pattern": pattern, "searchType": "content", "contextLines": 0}
				for k, v := range options {
					a[k] = v
				}
				initial := differentialCall(t, cs, "start_search", a)
				first, _, _ := strings.Cut(initial, "\n")
				m := header.FindStringSubmatch(first)
				if m == nil {
					t.Fatal(initial)
				}
				t.Logf("initial: %s", first)
				return m[2]
			}
			get := func(id string, offset, length int) string {
				t.Helper()
				// The differential helper logs raw results; these pages remain small.
				return differentialCall(t, cs, "get_more_search_results", args{"sessionId": id, "offset": offset, "length": length})
			}
			wait := func(id string, offset, length int) string {
				t.Helper()
				deadline := time.Now().Add(15 * time.Second)
				for {
					p := get(id, offset, length)
					if strings.Contains(p, "Status: COMPLETED\n") {
						return p
					}
					if time.Now().After(deadline) {
						t.Fatal("not complete", p)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			t.Run("live-stop-retain", func(t *testing.T) {
				id := begin("many.txt", "HIT", args{"timeout_ms": 0})
				deadline := time.Now().Add(5 * time.Second)
				var first []string
				for {
					p := get(id, 0, 3)
					if strings.Contains(p, "Status: COMPLETED\n") {
						t.Fatal("workload completed before live page could be observed", p)
					}
					_, rows := splitPage(normalizeSearch(p, id, root))
					if len(rows) == 3 {
						first = rows
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("no live rows", p)
					}
					time.Sleep(time.Millisecond)
				}
				listed := differentialCall(t, cs, "list_searches", args{})
				if !strings.Contains(listed, id) {
					t.Fatal("live ID missing", listed)
				}
				differentialCall(t, cs, "stop_search", args{"sessionId": id})
				p := wait(id, 0, 3)
				_, rows := splitPage(normalizeSearch(p, id, root))
				if !slices.Equal(first, rows) || !strings.HasSuffix(p, "⏹️ Stopped on request: results may be incomplete.") {
					t.Fatal("stop lost prefix or outcome", p, first)
				}
				tail := wait(id, -3, 1)
				_, rows = splitPage(normalizeSearch(tail, id, root))
				if len(rows) != 3 || !strings.Contains(tail, "Showing last 3 results") || strings.Contains(tail, "More results available") {
					t.Fatal(tail)
				}
			})
			t.Run("explicit-timeout", func(t *testing.T) {
				id := begin("many.txt", "HIT", args{"timeout_ms": 10})
				p := wait(id, 0, 3)
				if !strings.HasSuffix(p, "⏱️ Stopped after 10 ms: results may be incomplete.") {
					t.Fatal(p)
				}
				differentialCall(t, cs, "stop_search", args{"sessionId": id})
				if after := wait(id, 0, 3); normalizeSearch(after, id, root) != normalizeSearch(p, id, root) {
					t.Fatal("stop altered timed out page", after, p)
				}
			})
			t.Run("large-context-and-pages", func(t *testing.T) {
				id := begin("context.txt", "MATCH", args{"contextLines": 1500, "timeout_ms": 0})
				p := wait(id, 1500, 2)
				_, rows := splitPage(normalizeSearch(p, id, root))
				if !strings.Contains(p, "Total results: 1 match (3001 rows with context)") ||
					!slices.Equal(rows, []string{"📄 context.txt:1501 - MATCH", "   context.txt:1502 · after"}) {
					t.Fatal(p)
				}
				first := wait(id, 0, 2)
				if !strings.Contains(first, "context.txt:1 · before") || !strings.Contains(first, "context.txt:2 · before") {
					t.Fatal(first)
				}
				last := wait(id, -2, 1)
				if !strings.Contains(last, fmt.Sprintf("context.txt:%d · after", 3001)) || !strings.Contains(last, "context.txt:3000 · after") {
					t.Fatal(last)
				}
				differentialCall(t, cs, "stop_search", args{"sessionId": id})
			})
		})
	}
}
