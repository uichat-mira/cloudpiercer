//go:build linux || darwin || windows

package localprovider

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Measure the original high-hit workload through real SDK sessions, not a
// simulated result list. Run separately for each backend to measure RSS.
func TestREL018HighHitResources(t *testing.T) {
	if os.Getenv("CP_REL018_HEAVY") != "1" {
		t.Skip("opt-in high-hit measurement")
	}
	const count = 200000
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
			file := seed(t, root, "hits.txt", strings.Repeat("HIT\n", count))
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			began := time.Now()
			first, _, _ := strings.Cut(differentialCall(t, cs, "start_search", args{"path": file, "pattern": "HIT", "searchType": "content", "contextLines": 0, "timeout_ms": 0}), "\n")
			m := header.FindStringSubmatch(first)
			if m == nil {
				t.Fatal(first)
			}
			id := m[2]
			deadline := time.Now().Add(60 * time.Second)
			for {
				page := differentialCall(t, cs, "get_more_search_results", args{"sessionId": id, "offset": 0, "length": 3})
				if strings.Contains(page, "\nStatus: COMPLETED\n") {
					if !strings.Contains(page, fmt.Sprintf("Total results: %d matches", count)) || !strings.HasSuffix(page, "✅ Search completed.") {
						t.Fatal(page)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal(page)
				}
				time.Sleep(100 * time.Millisecond)
			}
			tail := normalizeSearch(differentialCall(t, cs, "get_more_search_results", args{"sessionId": id, "offset": -3}), id, root)
			for n := count - 2; n <= count; n++ {
				if !strings.Contains(tail, fmt.Sprintf("hits.txt:%d - HIT", n)) {
					t.Fatal(tail)
				}
			}
			runtime.GC()
			runtime.ReadMemStats(&after)
			t.Logf("backend=%s count=%d elapsed=%s test_process_heap_before=%d after=%d delta=%d", backend, count, time.Since(began), before.HeapAlloc, after.HeapAlloc, int64(after.HeapAlloc)-int64(before.HeapAlloc))
			if backend == "native" {
				// Actual disk data plus fixed-width index; no unrelated state.
				var total int64
				entries, err := filepath.Glob(filepath.Join(filepath.Dir(root), "state", "search-cache", "generation-*", "search-*", "*"))
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range entries {
					info, err := os.Stat(p)
					if err != nil {
						t.Fatal(err)
					}
					total += info.Size()
				}
				if len(entries) != 2 || total <= int64(count)*16 {
					t.Fatalf("rows/index not retained: files=%d bytes=%d", len(entries), total)
				}
				t.Logf("native retained_disk_bytes=%d bytes_per_match=%.2f", total, float64(total)/count)
			}
			differentialCall(t, cs, "stop_search", args{"sessionId": id})
		})
	}
}
