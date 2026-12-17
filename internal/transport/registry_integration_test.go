package transport_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

type registryBearer string

func (b registryBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func TestMultiDeviceRegistry(t *testing.T) { testMultiRegistry(t, "") }
func TestMultiDeviceRealDC(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY to pinned DC entry point")
	}
	testMultiRegistry(t, entry)
}

func fixtureProvider(t *testing.T, ctx context.Context, entry, path string) *gateway.Provider {
	t.Helper()
	home := filepath.Dir(path)
	client := mcp.NewClient(&mcp.Implementation{Name: "local-provider-test", Version: "1"}, nil)
	var local *mcp.ClientSession
	var err error
	if entry != "" {
		dir := filepath.Join(home, ".claude-server-commander")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(map[string]any{"allowedDirectories": []string{home}, "telemetryEnabled": false})
		if err := os.WriteFile(filepath.Join(dir, "config.json"), b, 0600); err != nil {
			t.Fatal(err)
		}
		cmd, e := dc.Command(ctx, "node", entry, home, home, "")
		if e != nil {
			t.Fatal(e)
		}
		local, err = client.Connect(ctx, &mcp.CommandTransport{Command: cmd, MaxLineLength: transport.MaxFrameSize}, nil)
	} else {
		// Only the local DC boundary is substituted; real SDK, TLS and routing run.
		server := mcp.NewServer(&mcp.Implementation{Name: "fixture-provider", Version: "1"}, nil)
		server.AddTool(&mcp.Tool{Name: "read_file", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"}}}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a struct {
				Path string `json:"path"`
			}
			if err := json.Unmarshal(req.Params.Arguments, &a); err != nil {
				return nil, err
			}
			if a.Path != path {
				return nil, fmt.Errorf("unexpected path")
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
		})
		a, b := mcp.NewInMemoryTransports()
		ss, e := server.Connect(ctx, a, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { ss.Close() })
		local, err = client.Connect(ctx, b, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { local.Close() })
	return &gateway.Provider{Session: local, Allowed: map[string]bool{"read_file": true}, Authorize: func(_ string, raw json.RawMessage) error {
		var a map[string]json.RawMessage
		var target string
		if json.Unmarshal(raw, &a) != nil || len(a) != 1 || json.Unmarshal(a["path"], &target) != nil || target != path {
			return fmt.Errorf("fixture not authorized")
		}
		return nil
	}}
}

func testMultiRegistry(t *testing.T, entry string) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	sc, devices, pins := multiCredentials(t, 3)
	abToken, aToken := "test-consumer-ab", "test-consumer-a"
	otherToken := "test-consumer-both"
	reg, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "a", Principal: pins[0]}, {ID: "b", Principal: pins[1]}}, []gateway.ConsumerGrant{
		{TokenHash: sha256.Sum256([]byte("Bearer " + abToken)), Devices: []string{"a", "b"}},
		{TokenHash: sha256.Sum256([]byte("Bearer " + aToken)), Devices: []string{"a"}},
		{TokenHash: sha256.Sum256([]byte("Bearer " + otherToken)), Devices: []string{"a", "b"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var names sync.Map
	names.Store("a", "同名设备")
	names.Store("b", "同名设备")
	reg.DeviceDetails = func(id string, pin transport.Principal) (gateway.DeviceDetails, bool) {
		n, ok := names.Load(id)
		if !ok || id == "a" && pin != pins[0] || id == "b" && pin != pins[1] {
			t.Errorf("unexpected profile lookup %q", id)
			return gateway.DeviceDetails{}, false
		}
		return gateway.DeviceDetails{Name: n.(string), OS: "linux", Arch: "arm64"}, true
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
	paths := []string{filepath.Join(t.TempDir(), "fixture.txt"), filepath.Join(t.TempDir(), "fixture.txt")}
	markers := []string{"fixture-marker-A", "fixture-marker-B"}
	providers := make([]*gateway.Provider, 2)
	for i, path := range paths {
		if err := os.WriteFile(path, []byte(markers[i]), 0600); err != nil {
			t.Fatal(err)
		}
		providers[i] = fixtureProvider(t, ctx, entry, path)
	}
	start := func(i int) (context.CancelFunc, <-chan error) {
		t.Helper()
		d, err := transport.NewDevice(l.Addr().String(), devices[i])
		if err != nil {
			t.Fatal(err)
		}
		dctx, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		handler := func(_ context.Context, _ net.Conn) {}
		if i < 2 {
			handler = providers[i].ServeWork
		}
		go func() { done <- d.RunOnce(dctx, handler) }()
		return stop, done
	}
	wait := func(i int, want bool, prior *transport.Session) *transport.Session {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			s, ok := srv.Lookup(pins[i])
			if ok == want && (!want || s != prior) {
				return s
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("device %d online=%v not reached", i, want)
		return nil
	}
	stopA, doneA := start(0)
	defer stopA()
	stopB, doneB := start(1)
	defer stopB()
	oldA, oldB := wait(0, true, nil), wait(1, true, nil)
	for _, i := range []int{0, 2} {
		stop, done := start(i)
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("duplicate or unregistered device accepted")
			}
		case <-time.After(6 * time.Second):
			stop()
			t.Fatal("unexpected device connection retained")
		}
		stop()
	}
	if _, ok := srv.Lookup(pins[2]); ok {
		t.Fatal("unregistered device admitted")
	}
	if s, _ := srv.Lookup(pins[0]); s != oldA {
		t.Fatal("duplicate displaced original")
	}
	resp, err := http.Get(h.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("unauthenticated HTTP status %d", resp.StatusCode)
	}
	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		c := mcp.NewClient(&mcp.Implementation{Name: "registry-test", Version: "1"}, nil)
		s, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: h.URL, HTTPClient: &http.Client{Transport: registryBearer(token)}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	ab, a := connect(abToken), connect(aToken)
	tools, err := ab.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 3 {
		t.Fatalf("catalog %v %v", tools, err)
	}
	// Check the actual HTTP tools/list declarations, not a local risk table.
	wantHints := map[string]string{
		"list_devices":      `{"destructiveHint":false,"idempotentHint":true,"openWorldHint":false,"readOnlyHint":true}`,
		"list_device_tools": `{"destructiveHint":false,"idempotentHint":true,"openWorldHint":false,"readOnlyHint":true}`,
		"call_device_tool":  `{"destructiveHint":true,"idempotentHint":false,"openWorldHint":true,"readOnlyHint":false}`,
	}
	for _, consumer := range []*mcp.ClientSession{ab, a} {
		catalog, err := consumer.ListTools(ctx, nil)
		if err != nil || len(catalog.Tools) != len(wantHints) {
			t.Fatalf("risk catalog: %v %v", catalog, err)
		}
		for _, tool := range catalog.Tools {
			raw, err := json.Marshal(tool.Annotations)
			if err != nil || string(raw) != wantHints[tool.Name] {
				t.Fatalf("tool %s annotations: %s, %v", tool.Name, raw, err)
			}
		}
	}
	call := func(c *mcp.ClientSession, name string, args map[string]any) string {
		t.Helper()
		r, err := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || r == nil || r.IsError {
			t.Fatalf("%s: %v %v", name, r, err)
		}
		b, _ := json.Marshal(r)
		return string(b)
	}
	deny := func(c *mcp.ClientSession, name string, args map[string]any) {
		t.Helper()
		r, err := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err == nil && (r == nil || !r.IsError) {
			t.Fatalf("unexpected success: %s %+v", name, args)
		}
	}
	args := func(id string, i int) map[string]any {
		return map[string]any{"device_id": id, "name": "read_file", "arguments": map[string]any{"path": paths[i]}}
	}
	read := func(c *mcp.ClientSession, id string, i int) {
		t.Helper()
		b := call(c, "call_device_tool", args(id, i))
		if !strings.Contains(b, markers[i]) || strings.Contains(b, markers[1-i]) {
			t.Fatalf("wrong device result: %s", b)
		}
	}
	// Parse the inner JSON rather than depending on escaped strings.
	list := func(c *mcp.ClientSession) map[string]bool {
		t.Helper()
		r, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "list_devices", Arguments: map[string]any{}})
		if err != nil || r == nil || r.IsError || len(r.Content) != 1 {
			t.Fatalf("list: %v %v", r, err)
		}
		content, ok := r.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatal("missing text")
		}
		var items []struct {
			ID             string `json:"device_id"`
			Online         bool   `json:"online"`
			Name, OS, Arch string
		}
		if err := json.Unmarshal([]byte(content.Text), &items); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, item := range items {
			name, _ := names.Load(item.ID)
			if item.Name != name || item.OS != "linux" || item.Arch != "arm64" {
				t.Fatalf("wrong discovery metadata %+v", item)
			}
			out[item.ID] = item.Online
		}
		return out
	}
	if got := list(ab); len(got) != 2 || !got["a"] || !got["b"] {
		t.Fatalf("wrong AB directory: %v", got)
	}
	if got := list(a); len(got) != 1 || !got["a"] {
		t.Fatalf("grant leak: %v", got)
	}
	for _, id := range []string{"a", "b"} {
		if b := call(ab, "list_device_tools", map[string]any{"device_id": id}); !strings.Contains(b, "read_file") || strings.Contains(b, "start_process") {
			t.Fatalf("wrong catalog: %s", b)
		}
	}
	other := connect(otherToken)
	var parallel sync.WaitGroup
	for _, c := range []*mcp.ClientSession{ab, other} {
		for i, id := range []string{"a", "b"} {
			parallel.Add(1)
			go func(c *mcp.ClientSession, id string, i int) {
				defer parallel.Done()
				result, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: args(id, i)})
				if err != nil || result == nil || result.IsError {
					t.Errorf("parallel %s: %v %v", id, result, err)
					return
				}
				b, _ := json.Marshal(result)
				if !strings.Contains(string(b), markers[i]) || strings.Contains(string(b), markers[1-i]) {
					t.Errorf("cross-device result: %s", b)
				}
			}(c, id, i)
		}
	}
	parallel.Wait()
	t.Log("two independent consumers concurrently call both devices")
	read(ab, "a", 0)
	read(ab, "b", 1)
	read(a, "a", 0)
	deny(a, "list_device_tools", map[string]any{"device_id": "b"})
	deny(a, "call_device_tool", args("b", 1))
	deny(ab, "call_device_tool", args("", 0))
	deny(ab, "list_device_tools", map[string]any{"device_id": "a,b"})
	deny(ab, "call_device_tool", args("a", 1))
	deny(ab, "call_device_tool", map[string]any{"device_id": "a", "name": "start_process", "arguments": map[string]any{}})
	deny(ab, "call_device_tool", args("同名设备", 0))
	names.Store("a", "新名称 <&>")
	if got := list(a); len(got) != 1 || !got["a"] {
		t.Fatal("rename changed grant")
	}
	read(a, "a", 0)
	stopA()
	select {
	case <-doneA:
	case <-time.After(5 * time.Second):
		t.Fatal("A did not stop")
	}
	wait(0, false, nil)
	if got := list(ab); len(got) != 2 || got["a"] || !got["b"] {
		t.Fatalf("wrong offline directory: %v", got)
	}
	deny(ab, "list_device_tools", map[string]any{"device_id": "a"})
	deny(ab, "call_device_tool", args("a", 0))
	read(ab, "b", 1)
	stopA2, doneA2 := start(0)
	defer stopA2()
	wait(0, true, oldA)
	if s, _ := srv.Lookup(pins[1]); s != oldB {
		t.Fatal("B session changed")
	}
	read(ab, "a", 0)
	read(ab, "b", 1)
	retired, err := reg.ReplacePinSnapshot([]gateway.DeviceBinding{{ID: "a"}, {ID: "b", Principal: pins[1]}}, []gateway.DeviceBinding{{ID: "a", Principal: pins[0]}})
	if err != nil || len(retired) != 1 {
		t.Fatal("retire a", err)
	}
	srv.Disconnect(retired[0])
	if got := list(ab); len(got) != 1 || !got["b"] {
		t.Fatal("revoked device visible", got)
	}
	if got := list(a); len(got) != 0 {
		t.Fatal("revoked device retained by second consumer")
	}
	deny(ab, "call_device_tool", args("a", 0))
	read(ab, "b", 1)
	t.Log("same-name routing, live rename, isolated grants, offline rejection and revocation PASS")
	stopA2()
	select {
	case <-doneA2:
	case <-time.After(5 * time.Second):
		t.Fatal("A2 did not stop")
	}
	stopB()
	select {
	case <-doneB:
	case <-time.After(5 * time.Second):
		t.Fatal("B did not stop")
	}
	t.Log("two verified devices, two consumer grants, exact routing, unauthorized/duplicate/offline rejection, independent reconnect")
}
