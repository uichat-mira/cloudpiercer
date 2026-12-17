package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func TestDeviceNames(t *testing.T) {
	b, registry := managementFixture(t)
	pin := sha256.Sum256([]byte("device-49"))
	fp := fmt.Sprintf("%x", pin)
	disconnect := func(transport.Principal) {}
	if err := b.change("win", "owner", "", fp, disconnect); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(b.path)
	slot, _ := b.slot("win")
	if slot.displayName() != "设备 win" {
		t.Fatal(slot.displayName())
	}
	info := deviceinfo.Info{Hostname: "first", OS: "windows", Arch: "amd64"}
	if err := b.report(pin, info); err != nil {
		t.Fatal(err)
	}
	if err := b.rename("win", "foreign", fp, "bad"); err == nil {
		t.Fatal("foreign rename")
	}
	slot, _ = b.slot("win")
	if slot.displayName() != "first" {
		t.Fatal(slot)
	}
	if err := b.rename("win", "owner", fp, "办公机"); err != nil {
		t.Fatal(err)
	}
	info.Hostname = "second"
	if err := b.report(pin, info); err != nil {
		t.Fatal(err)
	}
	if err := b.report(pin, deviceinfo.Info{}); err != nil {
		t.Fatal(err)
	}
	b, err := newLiveBindings(b.path, registry())
	if err != nil {
		t.Fatal(err)
	}
	slot, _ = b.slot("win")
	if slot.displayName() != "办公机" || slot.Info != info {
		t.Fatal(slot)
	}
	if err := b.rename("win", "owner", fp, ""); err != nil {
		t.Fatal(err)
	}
	slot, _ = b.slot("win")
	if slot.displayName() != "second" {
		t.Fatal(slot)
	}
	after, _ := os.ReadFile(b.path)
	if !bytes.Equal(before, after) {
		t.Fatal("credential ledger changed")
	}
	if err := b.change("win", "owner", fp, "", disconnect); err != nil {
		t.Fatal(err)
	}
	if err := b.rename("win", "owner", fp, "bad"); err == nil {
		t.Fatal("revoked rename")
	}
	if err := b.report(pin, info); err == nil {
		t.Fatal("stale control")
	}
	slot, _ = b.slot("win")
	if slot.Info != (deviceinfo.Info{}) {
		t.Fatal("revoked metadata retained")
	}
}

// The loopback client uses the same disposable bearer as the HTTP fixture.
type discoveryBearer string

func (b discoveryBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

type discoveredDevice struct {
	ID     string `json:"device_id"`
	Online bool   `json:"online"`
	gateway.DeviceDetails
}

func discoveryClient(t *testing.T, endpoint, token string) func() []discoveredDevice {
	t.Helper()
	ctx := t.Context()
	c, err := mcp.NewClient(&mcp.Implementation{Name: "device-names", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: discoveryBearer(token)}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return func() []discoveredDevice {
		t.Helper()
		r, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "list_devices", Arguments: map[string]any{}})
		if err != nil || r == nil || r.IsError || len(r.Content) != 1 {
			t.Fatalf("list_devices: %v %v", r, err)
		}
		var items []discoveredDevice
		if err = json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &items); err != nil {
			t.Fatal(err)
		}
		return items
	}
}
func TestWebMCPDeviceNames(t *testing.T) {
	b, _ := managementFixture(t)
	h := httptest.NewServer(b.registry.Handler(func(transport.Principal) (*transport.Session, bool) { return nil, false }, false, false))
	t.Cleanup(h.Close)
	list := discoveryClient(t, h.URL, "consumer-fixture")
	if len(list()) != 0 {
		t.Fatal("unbound device exposed")
	}
	pin := sha256.Sum256([]byte("test device"))
	fp := fmt.Sprintf("%x", pin)
	disconnect := func(transport.Principal) {}
	if err := b.change("win", "owner", "", fp, disconnect); err != nil {
		t.Fatal(err)
	}
	check := func(name, platform, arch string) {
		t.Helper()
		got := list()
		if len(got) != 1 || got[0].ID != "win" || got[0].Name != name || got[0].OS != platform || got[0].Arch != arch || got[0].Online {
			t.Fatalf("wrong discovery: %+v", got)
		}
		slot, _ := b.slot("win")
		if slot.view().Name != got[0].Name {
			t.Fatal("Web and MCP disagree")
		}
	}
	check("设备 win", "", "")
	info := deviceinfo.Local()
	info.Hostname = "测试设备"
	if err := b.report(pin, info); err != nil {
		t.Fatal(err)
	}
	check(info.Hostname, info.OS, info.Arch)
	if err := b.rename("win", "owner", fp, "工作站"); err != nil {
		t.Fatal(err)
	}
	check("工作站", info.OS, info.Arch)
	if err := b.rename("win", "owner", fp, ""); err != nil {
		t.Fatal(err)
	}
	check(info.Hostname, info.OS, info.Arch)
	if err := b.change("win", "owner", fp, "", disconnect); err != nil {
		t.Fatal(err)
	}
	if len(list()) != 0 {
		t.Fatal("revoked device visible")
	}
	replacement := fmt.Sprintf("%x", sha256.Sum256([]byte("replacement")))
	if err := b.change("win", "owner", "", replacement, disconnect); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.deviceDetails("win", pin); ok {
		t.Fatal("stale grant saw replacement")
	}
	t.Logf("%s/%s: legacy fallback, metadata, live rename, restore, Web/MCP parity, revocation PASS", info.OS, info.Arch)
}
