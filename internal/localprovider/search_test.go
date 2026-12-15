//go:build linux || darwin || windows

package localprovider

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Match the gateway's anchored, first-text-item search handle contract.
var header = regexp.MustCompile(`^Started (content|file) search session: ([A-Za-z0-9_-]+)$`)

func start(t *testing.T, cs *mcp.ClientSession, input args) (string, string) {
	t.Helper()
	body := call(t, cs, "start_search", input, false)
	first, rest, _ := strings.Cut(body, "\n")
	m := header.FindStringSubmatch(first)
	if m == nil || (m[1] == "content") != (input["searchType"] == "content") ||
		!(strings.HasPrefix(rest, "Status: COMPLETED\n") || strings.HasPrefix(rest, "Status: RUNNING\n")) {
		t.Fatal("invalid search header", first)
	}
	return m[2], rest
}

// Wait for a small fixture's complete page, without pretending the
// initial response was already complete.
func completedPage(t *testing.T, cs *mcp.ClientSession, id string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		page := call(t, cs, "get_more_search_results", args{"sessionId": id, "offset": 0, "length": 100}, false)
		if strings.Contains(page, "Status: COMPLETED\n") {
			return page
		}
		if time.Now().After(deadline) {
			t.Fatal("search not complete", page)
		}
		time.Sleep(time.Millisecond)
	}
}

func checkInitialPrefix(t *testing.T, initial string, all []string) {
	t.Helper()
	_, rest, ok := strings.Cut(initial, "Initial results:\n")
	if !ok {
		return
	}
	var rows []string
	for _, line := range strings.Split(rest, "\n") {
		if strings.HasPrefix(line, "📁 ") || strings.HasPrefix(line, "📄 ") || strings.HasPrefix(line, "   ") {
			rows = append(rows, line)
		} else {
			break
		}
	}
	if len(rows) > 10 || len(rows) > len(all) || !slices.Equal(rows, all[:len(rows)]) {
		t.Fatal("unstable initial prefix", rows, all)
	}
	if strings.HasPrefix(initial, "Status: COMPLETED\n") && len(rows) != min(10, len(all)) {
		t.Fatal("incomplete completed preview", rows, all)
	}
}

// DC can visit files in parallel. Compare the complete row set, then compare
// page positions in the Go snapshot. Leave all non-row text intact.
func splitPage(s string) (string, []string) {
	before, rows, found := strings.Cut(s, "\nResults:\n")
	if !found {
		return s, nil
	}
	body, after, _ := strings.Cut(rows, "\n\n")
	return before + "\nResults:\n\n\n" + after, strings.Split(body, "\n")
}

func TestSearchPagesThroughSDK(t *testing.T) {
	cs, root := open(t, searchNames...)
	d := json.NewDecoder(strings.NewReader(contents(t, evidence+"rel018/linux.jsonl")))
	var fixture struct{ Fixtures map[string]string }
	if err := d.Decode(&fixture); err != nil || len(fixture.Fixtures) != 5 {
		t.Fatal(err)
	}
	for name, data := range fixture.Fixtures {
		seed(t, root, name, data)
	}
	type answer struct{ Content []struct{ Text string } }
	left := []string{"file-glob", "content-default", "content-hidden", "content-glob", "content-no-match", "content-context"}
	for d.More() {
		var row struct {
			Name                     string
			Args                     args
			Page, First, Next, Empty answer
		}
		if err := d.Decode(&row); err != nil {
			t.Fatal(err)
		}
		if row.Name == "empty-pattern-observation" {
			continue
		}
		i := slices.Index(left, row.Name)
		if i == -1 {
			t.Fatal("unexpected case", row.Name)
		}
		left = slices.Delete(left, i, i+1)
		t.Run(row.Name, func(t *testing.T) {
			row.Args["path"] = root
			id, initial := start(t, cs, row.Args)
			if strings.Contains(initial, root) {
				t.Fatal("absolute root disclosed")
			}
			completedPage(t, cs, id)
			var all []string
			for _, tc := range []struct {
				offset, length int
				want           answer
			}{{0, 20, row.Page}, {0, 1, row.First}, {1, 1, row.Next}, {20, 2, row.Empty}} {
				got := call(t, cs, "get_more_search_results", args{"sessionId": id, "offset": tc.offset, "length": tc.length}, false)
				want := strings.NewReplacer("<ID>", id, "<ROOT>/", "", "Runtime: <TIME>\n", "").Replace(tc.want.Content[0].Text)
				g, rows := splitPage(got)
				w, expected := splitPage(want)
				if g != w || len(rows) != len(expected) {
					t.Fatalf("page text differs: %q vs %q", got, want)
				}
				if tc.length == 20 {
					all = slices.Clone(rows)
					checkInitialPrefix(t, initial, all)
					slices.Sort(rows)
					slices.Sort(expected)
					if !slices.Equal(rows, expected) {
						t.Fatalf("rows %v vs DC %v", rows, expected)
					}
				} else if !slices.Equal(rows, all[min(tc.offset, len(all)):min(tc.offset+tc.length, len(all))]) {
					t.Fatal("unstable page")
				}
			}
			handle := args{"sessionId": id}
			if call(t, cs, "stop_search", handle, false) != "Search session "+id+" terminated successfully." {
				t.Fatal("stop")
			}
			if p := call(t, cs, "get_more_search_results", args{"sessionId": id, "length": 20}, false); !strings.Contains(p, "Status: COMPLETED\n") || !strings.HasSuffix(p, "✅ Search completed.") {
				t.Fatal(p)
			}
		})
	}
	if len(left) != 0 {
		t.Fatal("missing samples", left)
	}
	t.Log("6 DC cases x 4 public pages (full, first, next, past end), root-relative, runtime omitted")
}

func TestSearchIsolation(t *testing.T) {
	a, ar := open(t, names...)
	b, br := open(t, names...)
	for _, f := range []struct{ root, label string }{{ar, "alpha"}, {br, "beta"}} {
		seed(t, f.root, "one.txt", f.label+"\nneedle\nend")
	}
	input := args{"path": ".", "pattern": "needle", "searchType": "content"}
	aid, _ := start(t, a, input)
	bid, _ := start(t, b, input)
	completedPage(t, a, aid)
	completedPage(t, b, bid)
	if aid == bid {
		t.Fatal("duplicate ID")
	}
	for _, tc := range []struct {
		cs               *mcp.ClientSession
		id, other, label string
	}{{a, aid, bid, "alpha"}, {b, bid, aid, "beta"}} {
		if got := call(t, tc.cs, "list_searches", nil, false); got != "Active Searches (1):\n\nSession: "+tc.id {
			t.Fatal("list disclosed another grant")
		}
		for _, tool := range []string{"get_more_search_results", "stop_search"} {
			if call(t, tc.cs, tool, args{"sessionId": tc.other}, true) != call(t, tc.cs, tool, args{"sessionId": "unknown"}, true) {
				t.Fatal("foreign and missing handles distinguishable")
			}
		}
		t.Run(tc.label, func(t *testing.T) {
			t.Parallel()
			call(t, tc.cs, "edit_block", args{"file_path": "one.txt", "old_string": tc.label, "new_string": "changed"}, false)
			if !strings.HasSuffix(call(t, tc.cs, "read_file", args{"path": "one.txt"}, false), "\n\nchanged\nneedle\nend") {
				t.Fatal("file did not change after snapshot")
			}
			got := call(t, tc.cs, "get_more_search_results", args{"sessionId": tc.id, "offset": -3, "length": 1}, false)
			if !strings.Contains(got, "Showing last 3 results") || !strings.Contains(got, "one.txt:1 · "+tc.label+"\n") ||
				strings.Contains(got, "changed") || strings.Contains(got, "More results") {
				t.Fatal("snapshot or tail mismatch", got)
			}
			handle := args{"sessionId": tc.id}
			call(t, tc.cs, "stop_search", handle, false)
			call(t, tc.cs, "stop_search", handle, false)
			if p := call(t, tc.cs, "get_more_search_results", args{"sessionId": tc.id, "offset": -3, "length": 1}, false); p != got {
				t.Fatal("stop changed retained results", p, got)
			}
			if call(t, tc.cs, "list_searches", nil, false) != "Active Searches (1):\n\nSession: "+tc.id {
				t.Fatal("missing retained search")
			}
		})
	}
}

func TestSeparateGrantsSameRoot(t *testing.T) {
	a, root := open(t, searchNames...)
	seed(t, root, "same.txt", "hit")
	b := attach(t, loadGrant(t, filepath.Dir(root)))
	aid, _ := start(t, a, args{"path": ".", "pattern": "*.txt"})
	completedPage(t, a, aid)
	handle := args{"sessionId": aid}
	if call(t, b, "list_searches", nil, false) != "No active searches." {
		t.Fatal("shared directory leaked handle")
	}
	call(t, b, "get_more_search_results", handle, true)
	call(t, b, "stop_search", handle, true)
	if !strings.Contains(call(t, a, "get_more_search_results", handle, false), "📁 same.txt") {
		t.Fatal("other grant released the original snapshot")
	}
}

func TestSearchLimits(t *testing.T) {
	cs, root := open(t, searchNames...)
	prefix := strings.Repeat("🙂", 49) + "AB"
	seed(t, root, "context.md", prefix+"CD\nneedle\n")
	long, preview := start(t, cs, args{"path": ".", "searchType": "content", "pattern": "needle"})
	final := completedPage(t, cs, long)
	_, rows := splitPage(final)
	checkInitialPrefix(t, preview, rows)
	if !strings.Contains(final, "context.md:1 · "+prefix+"...\n") || strings.Contains(final, "ABCD") {
		t.Fatal("expected at most 100 UTF-16 units of context")
	}
	call(t, cs, "stop_search", args{"sessionId": long}, false)
	for i := range 12 {
		seed(t, root, fmt.Sprintf("item%02d.txt", i), "line")
	}
	query := args{"path": ".", "pattern": "*.txt"}
	id, initial := start(t, cs, query)
	final = completedPage(t, cs, id)
	_, rows = splitPage(final)
	checkInitialPrefix(t, initial, rows)
	if len(rows) != 12 {
		t.Fatal(final)
	}
	for _, input := range []args{{"sessionId": id, "length": 0}, {"sessionId": id, "offset": 1.5}, {"sessionId": id, "offset": nil}} {
		call(t, cs, "get_more_search_results", input, true)
	}
	for range 9 {
		next, _ := start(t, cs, query)
		completedPage(t, cs, next)
	}
	call(t, cs, "stop_search", args{"sessionId": id}, false)
	start(t, cs, query)

	limited, dir := open(t, "start_search")
	seed(t, dir, "unlisted.txt", "text")
	_, initial = start(t, limited, query)
	if strings.Contains(initial, "unlisted.txt") || strings.Contains(initial, "Total results") {
		t.Fatal("preview used an ungranted page operation")
	}
}
