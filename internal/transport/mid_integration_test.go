package transport_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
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
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func TestMIDResourceServer(t *testing.T) { testMIDResource(t, "", false) }
func TestMIDResourceRealDC(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY")
	}
	testMIDResource(t, entry, false)
}
func TestOwnedMIDResourceServer(t *testing.T) { testMIDResource(t, "", true) }
func TestOwnedMIDResourceRealDC(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY")
	}
	testMIDResource(t, entry, true)
}
func testMIDResource(t *testing.T, entry string, owned bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	const resource = "https://test.example/mcp"
	const app = "app-test-instance"
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	jwks, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{"kty": "OKP", "crv": "Ed25519", "use": "sig", "alg": "EdDSA", "kid": "test-key", "x": enc(pub)}}})
	v, err := mid.NewVerifier(app, resource, jwks)
	if err != nil {
		t.Fatal(err)
	}
	issue := func(account, device string, expiry time.Time) string {
		now := time.Now().Unix()
		body, _ := json.Marshal(map[string]any{"iss": mid.Issuer, "sub": account, "device_id": device, "aud": resource, "app_id": app, "service_id": mid.ServiceID, "resource": resource, "scope": []string{mid.Scope}, "iat": now - 10, "nbf": now - 10, "exp": expiry.Unix()})
		s := enc([]byte(`{"alg":"EdDSA","typ":"JWT","kid":"test-key"}`)) + "." + enc(body)
		return s + "." + enc(ed25519.Sign(priv, []byte(s)))
	}
	sc, devCfg, pins := multiCredentials(t, 2)
	var reg *gateway.MIDRegistry
	bindings := []gateway.DeviceBinding{{ID: "a", Principal: pins[0], Owner: "account-a"}, {ID: "b", Principal: pins[1], Owner: "account-b"}}
	if owned {
		reg, err = gateway.NewOwnedMIDRegistry(v)
		if err == nil {
			_, err = reg.Registry().ReplacePinSnapshot(bindings, nil)
		}
	} else {
		reg, err = gateway.NewMIDRegistry(bindings, []gateway.MIDGrant{
			{AccountID: "account-a", DeviceID: "terminal-a", Devices: []string{"a"}},
			{AccountID: "account-b", DeviceID: "terminal-b", Devices: []string{"b"}},
		}, v)
	}
	if err != nil {
		t.Fatal(err)
	}
	srv, err := transport.NewServer(reg.Registry().TransportTLS(sc))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sd := make(chan error, 1)
	go func() { sd <- srv.Serve(ctx, l) }()
	defer func() { cancel(); <-sd }()
	h := httptest.NewServer(reg.Handler(srv.Lookup, false))
	defer h.Close()
	paths := []string{filepath.Join(t.TempDir(), "a.txt"), filepath.Join(t.TempDir(), "b.txt")}
	markers := []string{"MID A fixture", "MID B fixture"}
	for i, path := range paths {
		if err := os.WriteFile(path, []byte(markers[i]), 0600); err != nil {
			t.Fatal(err)
		}
		provider := fixtureProvider(t, ctx, entry, path)
		d, err := transport.NewDevice(l.Addr().String(), devCfg[i])
		if err != nil {
			t.Fatal(err)
		}
		dc, stop := context.WithCancel(ctx)
		dd := make(chan error, 1)
		go func() { dd <- d.Run(dc, provider.ServeWork) }()
		defer func() { stop(); <-dd }()
	}
	for i := range pins {
		for deadline := time.Now().Add(5 * time.Second); ; {
			if _, ok := srv.Lookup(pins[i]); ok {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("device offline")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	check := func(token string, want int) {
		t.Helper()
		r, err := http.NewRequest("GET", h.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("status %d want %d", resp.StatusCode, want)
		}
	}
	expiry := time.Now().Add(5 * time.Minute)
	check("standalone-token", 401)
	check(issue("account-a", "terminal-a", time.Now().Add(-time.Second)), 401)
	if !owned {
		check(issue("account-a", "terminal-b", expiry), 403)
		check(issue("account-c", "terminal-a", expiry), 403)
	}
	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		c, err := mcp.NewClient(&mcp.Implementation{Name: "mid-test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: h.URL, HTTPClient: &http.Client{Transport: registryBearer(token)}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	if owned {
		empty := connect(issue("account-c", "unlisted-terminal", expiry))
		r, err := empty.CallTool(ctx, &mcp.CallToolParams{Name: "list_devices", Arguments: map[string]any{}})
		if err != nil || r == nil || r.IsError || r.Content[0].(*mcp.TextContent).Text != "[]" {
			t.Fatalf("unbound account must see empty collection: %v %v", r, err)
		}
	}
	for i, id := range []string{"a", "b"} {
		terminal := "terminal-" + id
		if owned {
			terminal = "never-preconfigured-" + id
		}
		c := connect(issue("account-"+id, terminal, expiry))
		r, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "list_devices", Arguments: map[string]any{}})
		if err != nil || r == nil || r.IsError {
			t.Fatalf("list: %v %v", r, err)
		}
		var list []struct {
			ID string `json:"device_id"`
		}
		if err := json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &list); err != nil || len(list) != 1 || list[0].ID != id {
			t.Fatalf("device leak: %+v %v", list, err)
		}
		call := func(id, path string) (*mcp.CallToolResult, error) {
			return c.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": id, "name": "read_file", "arguments": map[string]any{"path": path}}})
		}
		r, err = call(id, paths[i])
		if err != nil || r == nil || r.IsError {
			t.Fatalf("read: %v %v", r, err)
		}
		b, _ := json.Marshal(r)
		if !strings.Contains(string(b), markers[i]) {
			t.Fatalf("wrong result: %s", b)
		}
		r, err = call([]string{"a", "b"}[1-i], paths[1-i])
		if err == nil && r != nil && !r.IsError {
			t.Fatal("cross-account device accepted")
		}
	}
	if owned {
		// A new terminal of an existing owner receives the same resource access
		// through its own signed ticket, without updating config or the registry.
		c := connect(issue("account-a", "another-new-terminal", expiry))
		call := func(name string, args map[string]any) *mcp.CallToolResult {
			t.Helper()
			r, err := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
			if err != nil || r == nil {
				t.Fatalf("call %s: %v %v", name, r, err)
			}
			return r
		}
		read := map[string]any{"device_id": "a", "name": "read_file", "arguments": map[string]any{"path": paths[0]}}
		if call("call_device_tool", read).IsError {
			t.Fatal("new terminal denied")
		}
		retired := []gateway.DeviceBinding{bindings[0]}
		bindings[0].Principal = transport.Principal{}
		removed, err := reg.Registry().CommitPinSnapshot(bindings, retired, func() error { return nil })
		if err != nil || len(removed) != 1 || removed[0] != pins[0] {
			t.Fatalf("revoke: %v %v", removed, err)
		}
		for _, pin := range removed {
			srv.Disconnect(pin)
		}
		r := call("list_devices", map[string]any{})
		if r.IsError || r.Content[0].(*mcp.TextContent).Text != "[]" {
			t.Fatal("revoked resource still visible")
		}
		rejected, rejectErr := c.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: read})
		if rejectErr == nil && rejected != nil && !rejected.IsError {
			t.Fatal("existing consumer retained revoked access")
		}
		other := connect(issue("account-b", "new-terminal-b", expiry))
		r, err = other.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": "b", "name": "read_file", "arguments": map[string]any{"path": paths[1]}}})
		if err != nil || r == nil || r.IsError {
			t.Fatalf("other account affected: %v %v", r, err)
		}
	}
	t.Log("real Ed25519 test issuer; two devices, actual SDK/TLS and provider; no fallback")
}
