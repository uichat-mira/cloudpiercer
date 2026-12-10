package transport_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func TestManagedDCRegistry(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY to installed pinned DC")
	}
	workspace, state := t.TempDir(), t.TempDir()
	cfgFile := filepath.Join(t.TempDir(), "dc.json")
	cfgBytes, err := json.Marshal(dc.Config{Entry: entry, StateDir: state, AllowedDirectories: []string{workspace}, Tools: []string{"write_file", "read_file", "start_process", "read_process_output"}, AllowHostExecution: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgFile, cfgBytes, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := dc.Load(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	sc, deviceCfg, pin := credentials(t)
	const token = "managed-dc-test"
	registry, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "device", Principal: pin}}, []gateway.ConsumerGrant{{TokenHash: sha256.Sum256([]byte("Bearer " + token)), Devices: []string{"device"}}})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := transport.NewServer(registry.TransportTLS(sc))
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
	h := httptest.NewServer(registry.Handler(srv.Lookup, false, false))
	defer h.Close()
	d, err := transport.NewDevice(l.Addr().String(), deviceCfg)
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan *dc.Instance, 1)
	deviceDone := make(chan error, 1)
	go func() {
		deviceDone <- cfg.Run(ctx, func(gctx context.Context, inst *dc.Instance) error {
			select {
			case ready <- inst:
			case <-gctx.Done():
				return gctx.Err()
			}
			return d.Run(gctx, inst.Provider.ServeWork)
		})
	}()
	defer func() {
		cancel()
		select {
		case <-deviceDone:
		case <-time.After(10 * time.Second):
			t.Error("device leaked")
		}
	}()
	waitReady := func(previous *transport.Session) (*dc.Instance, *transport.Session) {
		t.Helper()
		var inst *dc.Instance
		select {
		case inst = <-ready:
		case <-time.After(25 * time.Second):
			t.Fatal("DC not ready")
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			if session, ok := srv.Lookup(pin); ok && session != previous {
				return inst, session
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("device did not register")
		return nil, nil
	}
	first, session := waitReady(nil)
	consumer := mcp.NewClient(&mcp.Implementation{Name: "managed-client", Version: "1"}, nil)
	client, err := consumer.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: h.URL, HTTPClient: &http.Client{Transport: registryBearer(token)}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(name string, args map[string]any) (*mcp.CallToolResult, error) {
		return client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	}
	good := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		r, err := call(name, args)
		if err != nil || r == nil || r.IsError {
			t.Fatalf("%s: %v %v", name, r, err)
		}
		return r
	}
	invoke := func(name, gen string, args map[string]any) map[string]any {
		r := map[string]any{"device_id": "device", "name": name, "arguments": args}
		if gen != "" {
			r["provider_generation"] = gen
		}
		return r
	}
	catalog := func() string {
		t.Helper()
		r := good("list_device_tools", map[string]any{"device_id": "device"})
		gen, ok := r.Meta["cloudpiercer/provider_generation"].(string)
		if !ok || gen == "" {
			t.Fatal("missing generation")
		}
		b, _ := json.Marshal(r)
		if !strings.Contains(string(b), "start_process") || strings.Contains(string(b), "set_config_value") {
			t.Fatalf("wrong catalog %s", b)
		}
		return gen
	}
	gen := catalog()
	path := filepath.Join(cfg.AllowedDirectories[0], "fixture.txt")
	good("call_device_tool", invoke("write_file", "", map[string]any{"path": path, "content": "managed-registry-marker"}))
	read := func() {
		t.Helper()
		r := good("call_device_tool", invoke("read_file", "", map[string]any{"path": path}))
		b, _ := json.Marshal(r)
		if !strings.Contains(string(b), "managed-registry-marker") {
			t.Fatalf("unexpected %s", b)
		}
	}
	read()
	started := good("call_device_tool", invoke("start_process", "", map[string]any{"command": "echo managed-registry-process", "timeout_ms": 1000}))
	if started.Meta["cloudpiercer/provider_generation"] != gen {
		t.Fatal("handle generation not forwarded")
	}
	if err := first.Provider.Session.Close(); err != nil {
		t.Logf("DC stdio close: %v", err)
	}
	_, _ = waitReady(session)
	newGen := catalog()
	if gen == newGen {
		t.Fatal("generation unchanged")
	}
	r, err := call("call_device_tool", invoke("read_process_output", gen, map[string]any{"pid": 123}))
	if err == nil && (r == nil || !r.IsError) {
		t.Fatal("stale generation accepted")
	}
	read()
	t.Log("managed DC through actual MCP SDK, mTLS work streams, authorized registry, generation forwarding and reconnect")
}
