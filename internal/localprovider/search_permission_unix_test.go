//go:build linux || darwin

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

func TestREL018PartialDifferential(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an ordinary OS user")
	}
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
			for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
				seed(t, root, name, "HIT\n")
			}
			seed(t, root, "b-dir/hidden.txt", "HIT\n")
			deniedDir := filepath.Join(root, "b-dir")
			if err := os.Chmod(deniedDir, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(deniedDir, 0700); err != nil {
					t.Error(err)
				}
			})
			denied := filepath.Join(root, "b.txt")
			if err := os.Chmod(denied, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(denied, 0600); err != nil {
					t.Error(err)
				}
			})
			if f, err := os.Open(denied); err == nil {
				f.Close()
				t.Fatal("fixture must be unreadable")
			}
			initial := differentialCall(t, cs, "start_search", args{"path": root, "searchType": "content", "pattern": "HIT", "contextLines": 0})
			first, _, _ := strings.Cut(initial, "\n")
			m := header.FindStringSubmatch(first)
			if m == nil {
				t.Fatal(initial)
			}
			id := m[2]
			deadline := time.Now().Add(15 * time.Second)
			for {
				page := differentialCall(t, cs, "get_more_search_results", args{"sessionId": id, "offset": 0, "length": 20})
				if strings.Contains(page, "\nStatus: COMPLETED\n") {
					_, rows := splitPage(normalizeSearch(page, id, root))
					slices.Sort(rows)
					want := []string{"📄 a.txt:1 - HIT", "📄 c.txt:1 - HIT"}
					warning := "⚠️ Completed, but some files couldn't be searched: local operation failed."
					if backend == "upstream" {
						warning = "⚠️  Warning: Some files were inaccessible due to permissions. Results may be incomplete."
					}
					if !slices.Equal(rows, want) || !strings.HasSuffix(page, warning) {
						t.Fatal(page, rows)
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatal(page)
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
}
