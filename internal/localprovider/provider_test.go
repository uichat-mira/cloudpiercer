//go:build linux || darwin || windows

package localprovider

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

var searchNames = []string{"start_search", "get_more_search_results", "list_searches", "stop_search"}
var names = append([]string{"read_file", "edit_block"}, searchNames...)
var extraReads = []string{"read_multiple_files", "list_directory", "get_file_info"}
var changes = []string{"write_file", "create_directory", "move_file"}
var wantMeta = mcp.Meta{mcp.MetaKeyServerInfo: args{"name": "cloudpiercer-local", "version": "0.0.1"}}

type args = map[string]any

const evidence = "../../docs/evidence/"

func seed(t *testing.T, root, name, data string) string {
	t.Helper()
	if !filepath.IsLocal(name) {
		t.Fatal("non-local fixture name")
	}
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func contents(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Only the host sees inert installation metadata and the synthetic protected
// marker. Nothing is executable and the sole granted directory is work.
func prepare(t *testing.T, tools ...string) (*dcgrant.Grant, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, root := filepath.Join(base, "state", "home"), filepath.Join(base, "work")
	for _, dir := range []string{home, root} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	seed(t, base, "package/package.json", `{"name":"@wonderwhy-er/desktop-commander","version":"0.3.5"}`)
	seed(t, base, "protected/marker", "synthetic-private-marker")
	data, err := json.Marshal(dc.Config{
		Node: seed(t, base, "bin/node", ""), Entry: seed(t, base, "package/dist/index.js", ""),
		StateDir: filepath.Dir(home), AllowedDirectories: []string{root}, Tools: tools,
	})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, base, "config.json", string(data))
	return loadGrant(t, base), root
}

func loadGrant(t *testing.T, base string) *dcgrant.Grant {
	t.Helper()
	g, err := dcgrant.Prepare(filepath.Join(base, "config.json"),
		filepath.Join(base, "state", "home"), filepath.Join(base, "protected", "marker"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := g.Close(); err != nil {
			t.Error(err)
		}
	})
	return g
}

func open(t *testing.T, tools ...string) (*mcp.ClientSession, string) {
	t.Helper()
	g, root := prepare(t, tools...)
	return attach(t, g), root
}

func attach(t *testing.T, g *dcgrant.Grant) *mcp.ClientSession {
	t.Helper()
	cs, closePair, err := Connect(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := closePair(); err != nil {
			t.Error(err)
		}
	})
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, input any, wantError bool) string {
	t.Helper()
	texts := callTexts(t, cs, name, input, wantError)
	if len(texts) != 1 || texts[0] == "" {
		t.Fatalf("%s: expected one nonempty text item", name)
	}
	return texts[0]
}

func callTexts(t *testing.T, cs *mcp.ClientSession, name string, input any, wantError bool) []string {
	t.Helper()
	r, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: input})
	if err != nil || r == nil || r.IsError != wantError || len(r.Content) == 0 ||
		r.StructuredContent != nil || !reflect.DeepEqual(r.Meta, wantMeta) || len(r.InputRequests) != 0 {
		t.Fatalf("%s: unexpected SDK result %+v, %v", name, r, err)
	}
	texts := make([]string, len(r.Content))
	for i, item := range r.Content {
		body, ok := item.(*mcp.TextContent)
		if !ok || len(body.Meta) > 0 || body.Annotations != nil {
			t.Fatalf("%s: expected plain text at index %d", name, i)
		}
		texts[i] = body.Text
	}
	return texts
}

func TestFrozenDiscovery(t *testing.T) {
	data := []byte(contents(t, evidence+"rel014/catalog.json"))
	if fmt.Sprintf("%x", sha256.Sum256(data)) != "50e743dd173f71c34ea1cae25ec642f59eb576999b2554b5a207f4ca91d1787f" {
		t.Fatal("unexpected frozen catalog")
	}
	var frozen struct{ Tools []args }
	if err := json.Unmarshal(data, &frozen); err != nil || len(frozen.Tools) != 25 {
		t.Fatal("catalog", err)
	}
	// The actual grant determines the catalog, never the number of tools
	// supported by this build or by an unrelated device.
	for _, grant := range [][]string{
		names, {"read_file"}, {"edit_block"}, {"start_search", "get_more_search_results"},
		slices.Concat(names, extraReads), extraReads, {"read_multiple_files"}, {"list_directory"}, {"get_file_info"},
		slices.Concat(names, extraReads, changes), changes, {"write_file"}, {"create_directory"}, {"move_file"},
	} {
		t.Run(strings.Join(grant, "+"), func(t *testing.T) {
			checkCatalog(t, frozen.Tools, grant)
		})
	}
}

func checkCatalog(t *testing.T, frozen []args, grant []string) {
	t.Helper()
	cs, root := open(t, grant...)
	page, err := cs.ListTools(t.Context(), nil)
	if err != nil || page.NextCursor != "" || len(page.Tools) != len(grant) ||
		!reflect.DeepEqual(page.Meta, wantMeta) {
		t.Fatal("discovery", err)
	}
	seen := make(map[string]bool)
	for _, tool := range page.Tools {
		if !slices.Contains(grant, tool.Name) || seen[tool.Name] || tool.Description == "" {
			t.Fatalf("unexpected tool %q", tool.Name)
		}
		seen[tool.Name] = true
		i := slices.IndexFunc(frozen, func(item args) bool { return item["name"] == tool.Name })
		if i < 0 {
			t.Fatal("missing frozen tool", tool.Name)
		}
		b, err := json.Marshal(tool)
		var got args
		if err != nil || strings.Contains(string(b), filepath.Dir(root)) || json.Unmarshal(b, &got) != nil {
			t.Fatal("invalid or sensitive catalog", err)
		}
		delete(got, "description") // intentionally describes the local subset
		// The Go SDK always serializes the default false for this hint.
		annotations, ok := got["annotations"].(args)
		if !ok || annotations["idempotentHint"] != false {
			t.Fatalf("unexpected SDK hint for %s", tool.Name)
		}
		delete(annotations, "idempotentHint")
		if tool.Name == "read_file" || tool.Name == "write_file" {
			props := got["inputSchema"].(args)["properties"].(args)
			want := args{"type": "string", "enum": []any{"base64"}, "description": "Explicit complete-file Base64 byte mode; omit for original text behavior."}
			if !reflect.DeepEqual(props["encoding"], want) {
				t.Fatal("byte schema", props["encoding"])
			}
			delete(props, "encoding")
		}
		if !reflect.DeepEqual(got, frozen[i]) {
			t.Fatalf("schema/annotation drift: got %v, want %v", got, frozen[i])
		}
		t.Logf("%s: frozen input schema, no output schema", tool.Name)
	}
}

func TestGrantRequired(t *testing.T) {
	g, _ := prepare(t, "read_file")
	// A host reporting an unknown capability must still fail as a whole.
	invalid := &dcgrant.Grant{Files: g.Files, Tools: []string{"read_file", "unsupported_fixture_tool"}}
	for _, tc := range []*dcgrant.Grant{nil, {}, invalid} {
		if cs, closePair, err := Connect(t.Context(), tc); err == nil || cs != nil || closePair != nil {
			t.Fatal("accepted missing or unsupported grant")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Connect(ctx, g); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	cs, root := open(t, "read_file")
	path := seed(t, root, "local.txt", "original")
	r, err := cs.ListTools(t.Context(), nil)
	if err != nil || len(r.Tools) != 1 || r.Tools[0].Name != "read_file" {
		t.Fatal("grant discovery", err)
	}
	for _, name := range []string{"write_file", "create_directory", "move_file", "edit_block", "start_search", "list_searches", "get_config"} {
		_, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args{
			"file_path": "local.txt", "old_string": "original", "new_string": "private-input",
		}})
		var rpc *jsonrpc.Error
		if !errors.As(err, &rpc) || rpc.Code != jsonrpc.CodeInvalidParams || strings.Contains(err.Error(), "private-input") {
			t.Fatalf("ungranted %s: %v", name, err)
		}
	}
	if contents(t, path) != "original" {
		t.Fatal("ungranted write")
	}
}

func TestClosedPair(t *testing.T) {
	g, _ := prepare(t, "read_file")
	cs, closePair, err := Connect(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(closePair(), closePair()); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.ListTools(t.Context(), nil); err == nil {
		t.Fatal("closed SDK session still usable")
	}
}
