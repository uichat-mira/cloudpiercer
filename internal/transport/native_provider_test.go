//go:build linux || darwin || windows

package transport_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/localprovider"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

// Actual candidate runtime, SDK, mTLS reverse streams, authenticated
// gateway and OS files; no Node or mocked local tool implementations.
func TestNativeDeviceRegistry(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("candidate Device requires a normal OS user")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seed := func(name, data string) string {
		t.Helper()
		p := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	state, work := filepath.Join(base, "state"), filepath.Join(base, "work")
	cwd := filepath.Join(work, "nested")
	for _, dir := range []string{state, cwd} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Inert phase-one install metadata is required by the existing grant
	// loader in this transition. The candidate must never execute it.
	seed("package/package.json", "{\"name\":\"@wonderwhy-er/desktop-commander\",\"version\":\"0.3.5\"}")
	marker := seed("private/marker", "private-canary")
	names := []string{"read_file", "write_file", "edit_block", "start_search", "get_more_search_results", "list_searches", "stop_search"}
	config, err := json.Marshal(dc.Config{Entry: seed("package/dist/index.js", "not executable"), Node: seed("bin/node", "not executable"), StateDir: state, AllowedDirectories: []string{work}, WorkingDirectory: cwd, Tools: names})
	if err != nil {
		t.Fatal(err)
	}
	cfg := seed("config.json", string(config))
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	sc, devTLS, pin := credentials(t)
	const tokenA = "native-A"
	const tokenB = "native-B"
	reg, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "native", Principal: pin}}, []gateway.ConsumerGrant{
		{TokenHash: sha256.Sum256([]byte("Bearer " + tokenA)), Devices: []string{"native"}},
		{TokenHash: sha256.Sum256([]byte("Bearer " + tokenB)), Devices: []string{"native"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := transport.NewServer(reg.TransportTLS(sc))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serverDone := make(chan error, 1)
	go func() { serverDone <- srv.Serve(ctx, l) }()
	defer func() {
		cancel()
		select {
		case <-serverDone:
		case <-time.After(5 * time.Second):
			t.Error("server leaked")
		}
	}()
	h := httptest.NewServer(reg.Handler(srv.Lookup, false, false))
	defer h.Close()
	d, err := transport.NewDevice(l.Addr().String(), devTLS)
	if err != nil {
		t.Fatal(err)
	}
	start := func() (*transport.Session, func()) {
		t.Helper()
		runCtx, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- localprovider.RunDevice(runCtx, d, cfg, marker) }()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			select {
			case err := <-done:
				stop()
				t.Fatalf("candidate exited before ready: %v", err)
			default:
			}
			if s, ok := srv.Lookup(pin); ok {
				return s, func() {
					stop()
					select {
					case err := <-done:
						if err != nil && !errors.Is(err, context.Canceled) {
							t.Error(err)
						}
					case <-time.After(10 * time.Second):
						t.Error("candidate leaked")
					}
					for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
						if _, ok := srv.Lookup(pin); !ok {
							return
						}
						time.Sleep(10 * time.Millisecond)
					}
					t.Error("candidate transport still registered")
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		stop()
		t.Fatal("candidate not ready")
		return nil, nil
	}
	_, stop := start()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	client := func(token string) *mcp.ClientSession {
		t.Helper()
		c, err := mcp.NewClient(&mcp.Implementation{Name: "native-consumer", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: h.URL, HTTPClient: &http.Client{Transport: registryBearer(token)}, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	a, b := client(tokenA), client(tokenB)
	call := func(c *mcp.ClientSession, tool, gen string, args map[string]any) (*mcp.CallToolResult, error) {
		p := map[string]any{"device_id": "native", "name": tool, "arguments": args}
		if gen != "" {
			p["provider_generation"] = gen
		}
		return c.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: p})
	}
	good := func(c *mcp.ClientSession, tool, gen string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		r, e := call(c, tool, gen, args)
		if e != nil || r == nil || r.IsError {
			t.Fatalf("%s: %v %v", tool, r, e)
		}
		return r
	}
	denied := func(c *mcp.ClientSession, tool, gen string, args map[string]any) {
		t.Helper()
		r, e := call(c, tool, gen, args)
		if e == nil && (r == nil || !r.IsError) {
			t.Fatalf("%s unexpectedly admitted: %v", tool, r)
		}
		if r != nil {
			raw, _ := json.Marshal(r)
			if strings.Contains(string(raw), "private-canary") {
				t.Fatal("protected content leaked")
			}
		}
	}
	txt := func(r *mcp.CallToolResult) string {
		t.Helper()
		if len(r.Content) == 0 {
			t.Fatal("missing result")
		}
		return r.Content[0].(*mcp.TextContent).Text
	}
	catalog := func(c *mcp.ClientSession) string {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: "list_device_tools", Arguments: map[string]any{"device_id": "native"}})
		if e != nil || r == nil || r.IsError {
			t.Fatal(r, e)
		}
		var tools []*mcp.Tool
		if err := json.Unmarshal([]byte(txt(r)), &tools); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, v := range tools {
			got = append(got, v.Name)
			if v.InputSchema == nil {
				t.Fatal("missing schema")
			}
		}
		want := slices.Clone(names)
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatal(got, want)
		}
		gen, ok := r.Meta["cloudpiercer/provider_generation"].(string)
		if !ok || gen == "" {
			t.Fatal("missing generation")
		}
		return gen
	}
	gen := catalog(a)
	if catalog(b) != gen {
		t.Fatal("not a shared provider generation")
	}
	path := filepath.Join(cwd, "fixture.txt")
	good(a, "write_file", "", map[string]any{"path": "fixture.txt", "content": "native-marker"})
	if raw, e := os.ReadFile(path); e != nil || string(raw) != "native-marker" {
		t.Fatal(string(raw), e)
	}
	good(a, "edit_block", "", map[string]any{"file_path": path, "old_string": "native-marker", "new_string": "edited-marker"})
	if got := txt(good(a, "read_file", "", map[string]any{"path": path})); !strings.Contains(got, "edited-marker") {
		t.Fatal(got)
	}
	denied(a, "read_file", "", map[string]any{"path": marker})
	denied(a, "move_file", "", map[string]any{"source": path, "destination": path + ".moved"})
	r := good(a, "start_search", "", map[string]any{"path": work, "pattern": "fixture.txt", "searchType": "files", "literalSearch": true})
	first, _, _ := strings.Cut(txt(r), "\n")
	id := strings.TrimPrefix(first, "Started file search session: ")
	if !strings.HasPrefix(id, "search_") {
		t.Fatal(first)
	}
	if r.Meta["cloudpiercer/provider_generation"] != gen {
		t.Fatal("missing handle generation")
	}
	page := map[string]any{"sessionId": id, "offset": 0, "length": 10}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if text := txt(good(a, "get_more_search_results", gen, page)); strings.Contains(text, "fixture.txt") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("search never returned the fixture")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(txt(good(a, "list_searches", "", map[string]any{})), id) {
		t.Fatal("owner cannot list")
	}
	if strings.Contains(txt(good(b, "list_searches", "", map[string]any{})), id) {
		t.Fatal("foreign search listed")
	}
	denied(b, "get_more_search_results", gen, page)
	denied(a, "get_more_search_results", "", page)
	good(a, "stop_search", gen, map[string]any{"sessionId": id})
	stop()
	stop = nil
	entries, e := os.ReadDir(state)
	if e != nil || len(entries) != 1 || entries[0].Name() != "search-cache" || !entries[0].IsDir() {
		t.Fatal("private generation state not released", entries, e)
	}
	// The shared cache container and global lock intentionally survive; all
	// generation leases, extracted executables and search rows must be gone.
	entries, e = os.ReadDir(filepath.Join(state, "search-cache"))
	if e != nil || len(entries) != 1 || entries[0].Name() != ".lock" || entries[0].IsDir() {
		t.Fatal("native search generation not released", entries, e)
	}
	_, stop = start()
	if next := catalog(a); next == gen {
		t.Fatal("generation reused")
	}
	denied(a, "get_more_search_results", gen, page)
	t.Log("real candidate Device: write/edit/read, native search and paging, explicit cwd, grant denial, consumer ownership and fresh generation")
}
