//go:build linux || darwin || windows

package transport_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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
func TestNativeDeviceRegistry(t *testing.T)   { testNativeDeviceRegistry(t, false) }
func TestNativeTerminalRegistry(t *testing.T) { testNativeDeviceRegistry(t, true) }

func testNativeDeviceRegistry(t *testing.T, host bool) {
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
	if host {
		names = append(names, "start_process", "read_process_output", "interact_with_process", "force_terminate", "list_sessions", "list_processes", "read_multiple_files", "create_directory", "move_file", "list_directory", "get_file_info")
	}
	t.Setenv("CP_NATIVE_PRIVATE_CANARY", "must-not-be-inherited")
	config, err := json.Marshal(dc.Config{Entry: seed("package/dist/index.js", "not executable"), Node: seed("bin/node", "not executable"), StateDir: state, AllowedDirectories: []string{work}, WorkingDirectory: cwd, Tools: names, AllowHostExecution: host})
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
	var frozen struct{ Tools []map[string]any }
	data, err := os.ReadFile("../../docs/evidence/rel014/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &frozen); err != nil {
		t.Fatal(err)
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
			encoded, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var live map[string]any
			if err := json.Unmarshal(encoded, &live); err != nil {
				t.Fatal(err)
			}
			delete(live, "description")
			hints := live["annotations"].(map[string]any)
			if hints["idempotentHint"] != false {
				t.Fatal("unexpected SDK annotation", v.Name, hints)
			}
			delete(hints, "idempotentHint")
			if v.Name == "read_file" || v.Name == "write_file" {
				props := live["inputSchema"].(map[string]any)["properties"].(map[string]any)
				if !reflect.DeepEqual(props["encoding"], map[string]any{"type": "string", "enum": []any{"base64"}, "description": "Explicit complete-file Base64 byte mode; omit for original text behavior."}) {
					t.Fatal("byte mode schema drift", props)
				}
				delete(props, "encoding")
			}
			i := slices.IndexFunc(frozen.Tools, func(x map[string]any) bool { return x["name"] == v.Name })
			if i < 0 || !reflect.DeepEqual(live, frozen.Tools[i]) {
				t.Fatal("frozen schema drift", v.Name, live)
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
	if !host {
		denied(a, "move_file", "", map[string]any{"source": path, "destination": path + ".moved"})
		denied(a, "start_process", "", map[string]any{"command": "echo ungranted", "timeout_ms": 1000})
	} else {
		denied(a, "get_config", "", map[string]any{})
	}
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
	var pid int
	if host {
		shell, command, sleeper := "/bin/sh", "printf '>>> '; IFS= read -r line; printf 'reply:%s\\n>>> ' \"$line\"; IFS= read -r line; printf 'reply:%s\\n' \"$line\"; exit 7", "sleep 30"
		if runtime.GOOS == "windows" {
			shell = "powershell.exe"
			command = "[Console]::Write('>>> '); $line=[Console]::ReadLine(); [Console]::WriteLine('reply:'+$line); [Console]::Write('>>> '); $line=[Console]::ReadLine(); [Console]::WriteLine('reply:'+$line); exit 7"
			sleeper = "Start-Sleep -Seconds 30"
		}
		startProcess := func(command string, wait int) int {
			t.Helper()
			r := good(a, "start_process", "", map[string]any{"shell": shell, "command": command, "timeout_ms": wait})
			var pid int
			if _, e := fmt.Sscanf(txt(r), "Process started with PID %d", &pid); e != nil || pid <= 0 {
				t.Fatal(txt(r), e)
			}
			if r.Meta["cloudpiercer/provider_generation"] != gen {
				t.Fatal("missing process generation")
			}
			return pid
		}
		// Confirm the real shell cwd and that ambient service credentials
		// are not inherited. The fixture canary must never reach the child.
		if runtime.GOOS == "windows" {
			command = "Get-Content -LiteralPath 'fixture.txt'; if ($env:CP_NATIVE_PRIVATE_CANARY) { [Console]::WriteLine('private-env-leaked') }; " + command
		} else {
			command = "cat fixture.txt; printf '\\n'; if [ -n \"$CP_NATIVE_PRIVATE_CANARY\" ]; then printf 'private-env-leaked\\n'; fi; " + command
		}
		pid = startProcess(command, 4000)
		key := map[string]any{"pid": pid}
		if !strings.Contains(txt(good(a, "list_sessions", "", map[string]any{})), fmt.Sprintf("PID: %d,", pid)) {
			t.Fatal("active session missing")
		}
		if strings.Contains(txt(good(b, "list_sessions", "", map[string]any{})), fmt.Sprintf("PID: %d,", pid)) {
			t.Fatal("foreign session visible")
		}
		if !strings.Contains(txt(good(a, "list_processes", "", map[string]any{})), fmt.Sprintf("PID: %d,", pid)) {
			t.Fatal("OS process missing")
		}
		denied(b, "read_process_output", gen, key)
		denied(b, "interact_with_process", gen, map[string]any{"pid": pid, "input": "foreign"})
		denied(b, "force_terminate", gen, key)
		denied(a, "read_process_output", "", key)
		if got := txt(good(a, "read_process_output", gen, map[string]any{"pid": pid, "timeout_ms": 1000})); !strings.Contains(got, ">>> ") || !strings.Contains(got, "edited-marker") || strings.Contains(got, "private-env-leaked") {
			t.Fatal(got)
		}
		for _, input := range []string{"turn-one", "turn-two"} {
			got := txt(good(a, "interact_with_process", gen, map[string]any{"pid": pid, "input": input, "timeout_ms": 3000}))
			if !strings.Contains(got, "reply:"+input) || strings.Contains(got, "timeout reached") {
				t.Fatal(got)
			}
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			got := txt(good(a, "read_process_output", gen, map[string]any{"pid": pid, "offset": -20}))
			if strings.Contains(got, "exit code 7") {
				if !strings.Contains(got, "reply:turn-one") || !strings.Contains(got, "reply:turn-two") {
					t.Fatal(got)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("completed output unavailable", got)
			}
			time.Sleep(20 * time.Millisecond)
		}
		other := startProcess(sleeper, 100)
		if got := txt(good(a, "force_terminate", gen, map[string]any{"pid": other})); !strings.Contains(got, "Successfully initiated termination") {
			t.Fatal(got)
		}
		if got := txt(good(a, "list_sessions", "", map[string]any{})); strings.Contains(got, fmt.Sprintf("PID: %d,", other)) {
			t.Fatal(got)
		}
		// Another process remains active when Device generation closes.
		startProcess(sleeper, 100)
	}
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
	if host {
		denied(a, "read_process_output", gen, map[string]any{"pid": pid})
	}
	t.Logf("real candidate Device: %d frozen tool schemas, file/edit/search, explicit cwd, grant denial, consumer ownership, fresh generation; host terminal=%t", len(names), host)
}
