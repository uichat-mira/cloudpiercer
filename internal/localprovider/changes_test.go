//go:build linux || darwin || windows

package localprovider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/dc"
)

type changeCase struct {
	Name, Handler string
	Args          json.RawMessage
	Result        struct {
		Content []struct{ Type, Text string }
		IsError bool
	}
	State map[string]*string
}

// Pass the recorded arguments intact, especially the distinction between
// an omitted mode and an explicit rewrite.
func changeCases(t *testing.T, file, handler string, count int) []changeCase {
	t.Helper()
	var cases []changeCase
	for line := range strings.Lines(contents(t, evidence+"rel016/"+file+".jsonl")) {
		var row changeCase
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if row.Name != handler && row.Handler != handler {
			continue
		}
		if len(row.Result.Content) != 1 || row.Result.Content[0].Type != "text" {
			t.Fatal("unexpected DC change fixture")
		}
		cases = append(cases, row)
	}
	if len(cases) != count {
		t.Fatalf("got %d %s fixtures, want %d", len(cases), handler, count)
	}
	return cases
}

func checkFiles(t *testing.T, root string, state map[string]*string) {
	t.Helper()
	for name, want := range state {
		if !filepath.IsLocal(name) {
			t.Fatal("non-local fixture path")
		}
		path := filepath.Join(root, name)
		if want == nil {
			if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("%s: expected absent, got %v", name, err)
			}
		} else if contents(t, path) != *want {
			t.Fatalf("%s: file bytes differ", name)
		}
	}
}

func stat(t *testing.T, path string) fs.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestWriteFileThroughSDK(t *testing.T) {
	cs, root := open(t, "write_file")
	for i, row := range changeCases(t, "write", "handleWriteFile", 10) {
		got := call(t, cs, "write_file", row.Args, row.Result.IsError)
		want := row.Result.Content[0].Text
		switch {
		case !row.Result.IsError:
			if got != want {
				t.Fatalf("write %d: got %q, want %q", i+1, got, want)
			}
		case strings.HasPrefix(want, "Error: Write rejected to prevent accidental data loss:"):
			if got != "Write failed. Nonempty files require explicit append or rewrite." {
				t.Fatal("omitted mode", got)
			}
		case strings.HasPrefix(want, "Error: ENOENT:"):
			if got != "File or search not found." {
				t.Fatal("missing parent", got)
			}
		default:
			t.Fatalf("unknown write failure %d", i+1)
		}
		if len(row.State) != 1 {
			t.Fatal("missing write state")
		}
		checkFiles(t, root, row.State)
		t.Logf("write %d: isError=%t, bytes or absence verified", i+1, row.Result.IsError)
	}
}

func TestCreateDirectoryThroughSDK(t *testing.T) {
	cs, root := open(t, "create_directory")
	plain := seed(t, root, "plain.txt", "untouched")
	before := stat(t, plain)
	var first fs.FileInfo
	for i, row := range changeCases(t, "linux", "handleCreateDirectory", 3) {
		got := call(t, cs, "create_directory", row.Args, row.Result.IsError)
		want := row.Result.Content[0].Text
		if row.Result.IsError {
			if !strings.HasPrefix(want, "Error: EEXIST:") || got != "Destination already exists." {
				t.Fatal("file collision", got)
			}
		} else if got != want {
			t.Fatalf("mkdir %d: %q, want %q", i+1, got, want)
		}
		leaf := stat(t, filepath.Join(root, "nested", "leaf"))
		if !leaf.IsDir() || first != nil && !os.SameFile(first, leaf) ||
			!os.SameFile(before, stat(t, plain)) || contents(t, plain) != "untouched" {
			t.Fatal("directory identity or colliding file changed")
		}
		first = leaf
		t.Logf("mkdir %d: isError=%t, directory and file verified", i+1, row.Result.IsError)
	}
}

func TestMoveFileThroughSDK(t *testing.T) {
	// The fourth DC move replaces a file. Seed each row independently so
	// refusal there cannot invalidate the original missing-source case.
	const body = "穿云\r\nB"
	for i, row := range changeCases(t, "move", "handleMoveFile", 6) {
		t.Run(fmt.Sprint(i+1), func(t *testing.T) {
			cs, root := open(t, "move_file")
			if err := os.Mkdir(filepath.Join(root, "out"), 0700); err != nil {
				t.Fatal(err)
			}
			var a struct{ Source, Destination string }
			if err := json.Unmarshal(row.Args, &a); err != nil || !filepath.IsLocal(a.Source) || !filepath.IsLocal(a.Destination) {
				t.Fatal("bad move fixture", err)
			}
			src, dst := filepath.Join(root, a.Source), filepath.Join(root, a.Destination)
			if i == 4 {
				seed(t, root, a.Destination, body)
			} else {
				seed(t, root, a.Source, body)
			}
			if i == 3 {
				seed(t, root, a.Destination, "old")
			}
			// A case-insensitive volume may already resolve Foo.txt to foo.txt.
			if _, err := os.Lstat(dst); err == nil && (i == 0 || i == 3) {
				oldSrc, oldDst, previous := stat(t, src), stat(t, dst), contents(t, dst)
				if row.Result.IsError || call(t, cs, "move_file", row.Args, true) != "Destination already exists." ||
					!os.SameFile(oldSrc, stat(t, src)) || !os.SameFile(oldDst, stat(t, dst)) {
					t.Fatal("destination guard")
				}
				checkFiles(t, root, map[string]*string{a.Source: new(body), a.Destination: &previous})
				t.Log("DC replacement declined, both entries and bytes preserved")
				return
			}
			got := call(t, cs, "move_file", row.Args, row.Result.IsError)
			want := row.Result.Content[0].Text
			if row.Result.IsError {
				if !strings.HasPrefix(want, "Error: ENOENT:") || got != "File or search not found." {
					t.Fatal("missing path", got)
				}
			} else if got != want {
				t.Fatalf("move: %q, want %q", got, want)
			}
			checkFiles(t, root, row.State)
			t.Logf("DC isError=%t, both endpoints verified", row.Result.IsError)
		})
	}
}

// Each synthetic configuration is reloaded into a new grant. Never mutate
// an existing grant to simulate a permission change.
func nextChangeClient(t *testing.T, base string, update func(*dc.Config)) *mcp.ClientSession {
	t.Helper()
	var cfg dc.Config
	if err := json.Unmarshal([]byte(contents(t, filepath.Join(base, "config.json"))), &cfg); err != nil {
		t.Fatal(err)
	}
	update(&cfg)
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	seed(t, base, "config.json", string(data))
	return attach(t, loadGrant(t, base))
}

func TestIndependentChangeGrants(t *testing.T) {
	requests := map[string]args{
		"write_file":       {"path": "note", "mode": "rewrite", "content": "changed"},
		"move_file":        {"source": "note", "destination": "destination"},
		"create_directory": {"path": "created/leaf"},
		"delete_file":      {"path": "note"},
		"remove_file":      {"path": "note"},
		"read_file":        {"path": "note"},
		"get_file_info":    {"path": "note"},
	}
	g, root := prepare(t, changes...)
	cs, closePair, err := Connect(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	call(t, cs, "write_file", args{"path": "note", "content": "original"}, false)
	if err := closePair(); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "move_file", Arguments: requests["move_file"]}); err == nil {
		t.Fatal("closed connection retained move access")
	}
	path := filepath.Join(root, "note")
	old := stat(t, path)
	for _, allowed := range append([]string{"read_file"}, changes...) {
		t.Run(allowed, func(t *testing.T) {
			cs := nextChangeClient(t, filepath.Dir(root), func(cfg *dc.Config) { cfg.Tools = []string{allowed} })
			page, err := cs.ListTools(t.Context(), nil)
			if err != nil || len(page.Tools) != 1 || page.Tools[0].Name != allowed {
				t.Fatal("new session inherited tools", err)
			}
			for name, input := range requests {
				if name == allowed {
					continue
				}
				r, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: input})
				var rpc *jsonrpc.Error
				if r != nil || !errors.As(err, &rpc) || rpc.Code != jsonrpc.CodeInvalidParams {
					t.Fatalf("ungranted %s: %v", name, err)
				}
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 ||
				!os.SameFile(old, stat(t, path)) || contents(t, path) != "original" {
				t.Fatal("ungranted call changed the workspace", err)
			}
		})
	}
}

func TestChangeDirectoryScope(t *testing.T) {
	one, root := open(t, append([]string{"read_file"}, changes...)...)
	base := filepath.Dir(root)
	other := filepath.Join(base, "other")
	protected := filepath.Join(base, "protected", "marker")
	seed(t, root, "note", "first")
	foreign := seed(t, other, "note", "second")
	// A new grant for the same first root can also use the second one.
	// Neither grant may move between them, even when both are approved.
	two := nextChangeClient(t, base, func(cfg *dc.Config) {
		cfg.AllowedDirectories = append(cfg.AllowedDirectories, other)
	})
	if got := call(t, two, "read_file", args{"path": foreign}, false); !strings.HasSuffix(got, "\n\nsecond") {
		t.Fatal("second grant missing its second directory")
	}
	deny := func(cs *mcp.ClientSession, tool string, input args) {
		t.Helper()
		if got := call(t, cs, tool, input, true); got != "Access denied." {
			t.Fatal(tool, got)
		}
	}
	deny(one, "read_file", args{"path": foreign})
	deny(one, "write_file", args{"path": foreign, "content": "changed", "mode": "rewrite"})
	deny(one, "create_directory", args{"path": "../other/new"})
	for _, cs := range []*mcp.ClientSession{one, two} {
		deny(cs, "write_file", args{"path": protected, "content": "changed", "mode": "rewrite"})
		deny(cs, "create_directory", args{"path": "../protected/new"})
		for _, pair := range [][2]string{
			{"note", filepath.Join(other, "new")}, {foreign, "new"},
			{"note", "../other/new"}, {"../other/note", "new"},
			{"note", "../protected/new"}, {protected, "new"},
			{"note", "~/new"}, {"~/note", "new"},
		} {
			deny(cs, "move_file", args{"source": pair[0], "destination": pair[1]})
		}
	}
	checkFiles(t, root, map[string]*string{"note": new("first"), "new": nil})
	checkFiles(t, other, map[string]*string{"note": new("second"), "new": nil})
	checkFiles(t, base, map[string]*string{"protected/marker": new("synthetic-private-marker"), "protected/new": nil})
}

func TestChangeRefusals(t *testing.T) {
	cs, root := open(t, changes...)
	note := seed(t, root, "note", "unchanged")
	binary := seed(t, root, "binary", "\x00\xff")
	empty := seed(t, root, "empty", "")
	child := seed(t, root, "directory/child", "untouched")
	original := []fs.FileInfo{stat(t, note), stat(t, binary), stat(t, empty), stat(t, child)}
	long := strings.Repeat("a", 4097)
	const invalid = "Invalid arguments."
	const unsupported = "Unsupported local operation or option."
	const conflict = "Destination already exists."
	for i, tc := range []struct {
		tool  string
		input any
		want  string
	}{
		{"write_file", args{"path": "note", "mode": "rewrite"}, invalid},
		{"write_file", args{"path": "note", "mode": "rewrite", "content": nil}, invalid},
		{"write_file", args{"path": "note", "mode": nil, "content": ""}, invalid},
		{"write_file", args{"path": "note", "mode": "", "content": ""}, invalid},
		{"write_file", args{"path": "note", "mode": "other", "content": ""}, invalid},
		{"write_file", args{"path": "note", "mode": "rewrite", "content": 1}, invalid},
		{"write_file", args{"path": "note", "mode": "rewrite", "content": "changed", "origin": "ui"}, unsupported},
		{"write_file", args{"path": "note", "mode": "rewrite", "content": "YWJj", "encoding": "base64"}, invalid},
		{"write_file", json.RawMessage(`{"path":"note","mode":"rewrite","content":"a","content":"b"}`), invalid},
		{"write_file", args{"path": "note", "mode": "append", "content": "\x00"}, unsupported},
		{"write_file", args{"path": "binary", "mode": "rewrite", "content": "changed"}, unsupported},
		{"write_file", args{"path": "directory", "mode": "rewrite", "content": "changed"}, unsupported},
		{"write_file", args{"path": "file://fixture", "content": ""}, unsupported},
		{"write_file", args{"path": long, "content": ""}, invalid},
		{"create_directory", args{"Path": "new"}, invalid},
		{"create_directory", args{"path": nil}, invalid},
		{"create_directory", args{"path": "new", "extra": false}, invalid},
		{"create_directory", args{"path": "file://fixture"}, unsupported},
		{"create_directory", args{"path": long}, invalid},
		{"move_file", args{"source": "note"}, invalid},
		{"move_file", args{"source": nil, "destination": "new"}, invalid},
		{"move_file", args{"source": "note", "destination": "new", "overwrite": true}, invalid},
		{"move_file", args{"source": "directory", "destination": "new"}, unsupported},
		{"move_file", args{"source": "note", "destination": "empty"}, conflict},
		{"move_file", args{"source": "note", "destination": "directory"}, conflict},
		{"move_file", args{"source": "note", "destination": "file://fixture"}, unsupported},
		{"move_file", args{"source": "note", "destination": long}, invalid},
		{"move_file", args{"source": long, "destination": "new"}, invalid},
	} {
		if got := call(t, cs, tc.tool, tc.input, true); got != tc.want {
			t.Fatalf("case %d %s: %q, want %q", i+1, tc.tool, got, tc.want)
		}
	}
	for i, path := range []string{note, binary, empty, child} {
		if !os.SameFile(original[i], stat(t, path)) {
			t.Fatal("failed request replaced a file")
		}
	}
	checkFiles(t, root, map[string]*string{
		"note": new("unchanged"), "binary": new("\x00\xff"), "empty": new(""), "directory/child": new("untouched"),
	})
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 4 {
		t.Fatal("unexpected files after refusal", err)
	}
}

func TestWriteLimitsThroughSDK(t *testing.T) {
	cs, root := open(t, "write_file")
	one := strings.Repeat("a", 1<<20)
	call(t, cs, "write_file", args{"path": "note", "origin": "llm", "content": one}, false)
	checkFiles(t, root, map[string]*string{"note": &one})
	big := strings.Repeat("a", 16<<20)
	seed(t, root, "full", big[:len(big)-1])
	call(t, cs, "write_file", args{"path": "full", "mode": "append", "content": "a"}, false)
	seed(t, root, "over", big+"b")
	for _, tc := range []struct{ path, mode, body, want string }{
		{"note", "rewrite", one + "a", "Local limit exceeded."},
		{"note", "rewrite", one + one, "Invalid arguments."},
		{"full", "append", "a", "Local limit exceeded."},
		{"over", "rewrite", "a", "Local limit exceeded."},
	} {
		if got := call(t, cs, "write_file", args{"path": tc.path, "mode": tc.mode, "content": tc.body}, true); got != tc.want {
			t.Fatalf("%s: %q", tc.path, got)
		}
	}
	checkFiles(t, root, map[string]*string{"note": &one, "full": &big, "over": new(big + "b")})
	t.Log("1 MiB input and 16 MiB result accepted; oversized JSON, input, existing file and result refused")
}

func TestWriteReadonlyFileThroughSDK(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix file permissions and a non-root user")
	}
	cs, root := open(t, "write_file")
	path := seed(t, root, "note", "unchanged")
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	before := stat(t, path)
	for _, mode := range []string{"append", "rewrite"} {
		got := call(t, cs, "write_file", args{"path": "note", "content": "changed", "mode": mode}, true)
		if got != "Access denied." || !os.SameFile(before, stat(t, path)) || contents(t, path) != "unchanged" {
			t.Fatal("writable parent must not authorize replacement", mode, got)
		}
	}
}

func TestChangeWorkspaceIsolation(t *testing.T) {
	for _, body := range []string{"YWJj", "穿云"} {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			cs, root := open(t, append([]string{"read_file"}, changes...)...)
			call(t, cs, "create_directory", args{"path": "out"}, false)
			call(t, cs, "write_file", args{"path": "same.txt", "content": body}, false)
			call(t, cs, "move_file", args{"source": "same.txt", "destination": "out/note"}, false)
			if got := call(t, cs, "read_file", args{"path": "out/note"}, false); !strings.HasSuffix(got, "\n\n"+body) {
				t.Fatal("wrong workspace or unexpected decoding")
			}
			checkFiles(t, root, map[string]*string{"same.txt": nil, "out/note": &body})
		})
	}
}

func TestConcurrentAppendThroughSDK(t *testing.T) {
	cs, root := open(t, "write_file")
	const n = 8
	t.Run("one-grant", func(t *testing.T) {
		for i := range n {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				call(t, cs, "write_file", args{"path": "note", "mode": "append", "content": fmt.Sprint(i)}, false)
			})
		}
	})
	body := contents(t, filepath.Join(root, "note"))
	for i := range n {
		if len(body) != n || strings.Count(body, fmt.Sprint(i)) != 1 {
			t.Fatal("lost or repeated append", body)
		}
	}
}

func TestMoveDestinationCompetition(t *testing.T) {
	// Separate grant objects have independent localfs locks. The in-memory
	// handlers must still see one winner, with no replaced destination.
	for _, rival := range []mcp.CallToolParams{
		{Name: "move_file", Arguments: args{"source": "b", "destination": "dest"}},
		{Name: "write_file", Arguments: args{"path": "dest", "content": "B"}},
		{Name: "create_directory", Arguments: args{"path": "dest"}},
	} {
		t.Run(rival.Name, func(t *testing.T) {
			a, root := open(t, changes...)
			b := attach(t, loadGrant(t, filepath.Dir(root)))
			seed(t, root, "a", "A")
			seed(t, root, "b", "B")
			move := mcp.CallToolParams{Name: "move_file", Arguments: args{"source": "a", "destination": "dest"}}
			var results [2]*mcp.CallToolResult
			var errs [2]error
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i, req := range []*mcp.CallToolParams{&move, &rival} {
				cs := []*mcp.ClientSession{a, b}[i]
				wg.Go(func() {
					<-start
					results[i], errs[i] = cs.CallTool(t.Context(), req)
				})
			}
			close(start)
			wg.Wait()
			for i, result := range results {
				if errs[i] != nil || result == nil || len(result.Content) != 1 {
					t.Fatal("SDK call failed", i, errs[i])
				}
			}
			if results[0].IsError == results[1].IsError {
				t.Fatal("expected exactly one winner")
			}
			state := map[string]*string{"a": nil, "b": new("B"), "dest": new("A")}
			loser, want := 1, "Destination already exists."
			if results[0].IsError {
				loser = 0
				state["a"] = new("A")
				state["dest"] = new("B")
				switch rival.Name {
				case "move_file":
					state["b"] = nil
				case "create_directory":
					if !stat(t, filepath.Join(root, "dest")).IsDir() {
						t.Fatal("directory replaced")
					}
					delete(state, "dest")
				}
			} else if rival.Name == "write_file" {
				want = "Write failed. Nonempty files require explicit append or rewrite."
			}
			if got := results[loser].Content[0].(*mcp.TextContent).Text; got != want {
				t.Fatalf("losing request: %q, want %q", got, want)
			}
			checkFiles(t, root, state)
		})
	}
}
