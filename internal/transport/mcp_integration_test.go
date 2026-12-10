package transport_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func credentials(t *testing.T) (*tls.Config, *tls.Config, transport.Principal) {
	t.Helper()
	s, d, p := multiCredentials(t, 1)
	return s, d[0], p[0]
}

func multiCredentials(t *testing.T, n int, clientTTL ...time.Duration) (*tls.Config, []*tls.Config, []transport.Principal) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	issue := func(n int64, usage x509.ExtKeyUsage) tls.Certificate {
		p, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(n), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
		if usage == x509.ExtKeyUsageClientAuth && len(clientTTL) > 0 {
			leaf.NotAfter = now.Add(clientTTL[0])
		}
		b, err := x509.CreateCertificate(rand.Reader, leaf, root, p, key)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{b, der}, PrivateKey: k}
	}
	server := issue(2, x509.ExtKeyUsageServerAuth)
	var devices []*tls.Config
	var pins []transport.Principal
	for i := range n {
		device := issue(int64(3+i), x509.ExtKeyUsageClientAuth)
		devices = append(devices, &tls.Config{Certificates: []tls.Certificate{device}, RootCAs: roots})
		pins = append(pins, sha256.Sum256(device.Certificate[0]))
	}
	return &tls.Config{Certificates: []tls.Certificate{server}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert}, devices, pins
}

// Opt-in, real DC subprocess with disposable home and fixture. No public listener.
func TestDesktopCommanderVertical(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY to pinned DC entry point")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	home := t.TempDir()
	fixture := filepath.Join(home, "fixture.txt")
	marker := "Cloudpiercer real Desktop Commander integration"
	if err := os.WriteFile(fixture, []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(home, ".claude-server-commander")
	if err := os.Mkdir(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	config, _ := json.Marshal(map[string]any{"allowedDirectories": []string{home}, "telemetryEnabled": false})
	if err := os.WriteFile(filepath.Join(configDir, "config.json"), config, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", entry, "--no-onboarding")
	cmd.Dir = home
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + home, "DESKTOP_COMMANDER_DISABLE_TELEMETRY=1", "DC_FLAG_URL=http://127.0.0.1:1/disabled"}
	// DC is an existing local provider; do not let it inherit unrelated secrets.
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "cloudpiercer-device", Version: "0.0.1"}, nil)
	// The device uses the provider's supported protocol; the public-facing SDK
	// server has its own explicit modern version boundary.
	local, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, MaxLineLength: transport.MaxFrameSize}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	catalog, err := local.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("real DC catalog: %d tools on first page", len(catalog.Tools))
	provider := &gateway.Provider{Session: local, Allowed: map[string]bool{"read_file": true}}
	sc, dc, principal := credentials(t)
	token := "legacy-pilot-test"
	reg, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "pilot", Principal: principal}}, []gateway.ConsumerGrant{{TokenHash: sha256.Sum256([]byte("Bearer " + token)), Devices: []string{"pilot"}}})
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
			t.Error("server did not stop")
		}
	}()
	device, err := transport.NewDevice(l.Addr().String(), dc)
	if err != nil {
		t.Fatal(err)
	}
	deviceDone := make(chan error, 1)
	go func() { deviceDone <- device.RunOnce(ctx, provider.ServeWork) }()
	defer func() {
		cancel()
		select {
		case <-deviceDone:
		case <-time.After(5 * time.Second):
			t.Error("device did not stop")
		}
	}()
	var session *transport.Session
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if s, ok := srv.Lookup(principal); ok {
			session = s
			break
		}
		time.Sleep(time.Millisecond)
	}
	if session == nil {
		t.Fatal("device offline")
	}
	handler := reg.Handler(srv.Lookup, false, true)
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()
	consumer := mcp.NewClient(&mcp.Implementation{Name: "independent-smoke-client", Version: "0.0.1"}, nil)
	remote, err := consumer.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: httpServer.URL, HTTPClient: &http.Client{Transport: registryBearer(token)}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	tools, err := remote.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 1 || tools.Tools[0].Name != "read_file" {
		t.Fatalf("unexpected remote tools: %+v", tools.Tools)
	}
	t.Logf("remote SDK tools/list: %s", tools.Tools[0].Name)
	result, err := remote.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: map[string]any{"path": fixture}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError || !strings.Contains(string(b), marker) {
		t.Fatalf("unexpected real DC result: %s", b)
	}
	t.Logf("remote SDK tools/call result: %s", b)
	if _, err := remote.CallTool(ctx, &mcp.CallToolParams{Name: "start_process", Arguments: map[string]any{}}); err == nil {
		t.Fatal(fmt.Errorf("ungranted tool accepted"))
	}
}
