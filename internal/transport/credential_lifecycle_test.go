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
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func TestLiveCredentialLifecycle(t *testing.T) { testLiveCredentialLifecycle(t, "") }
func TestLiveCredentialLifecycleRealDC(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY")
	}
	testLiveCredentialLifecycle(t, entry)
}
func testLiveCredentialLifecycle(t *testing.T, entry string) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	sc, configs, pins := multiCredentials(t, 3)
	reg, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "a"}, {ID: "b", Principal: pins[1]}}, []gateway.ConsumerGrant{{TokenHash: sha256.Sum256([]byte("Bearer isolated-test")), Devices: []string{"a", "b"}}})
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
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, l) }()
	defer func() { cancel(); <-done }()
	h := httptest.NewServer(reg.Handler(srv.Lookup, false, false))
	defer h.Close()
	paths := []string{filepath.Join(t.TempDir(), "a.txt"), filepath.Join(t.TempDir(), "b.txt")}
	markers := []string{"credential-lifecycle-A", "credential-lifecycle-B"}
	providers := make([]*gateway.Provider, 2)
	for i, path := range paths {
		if err := os.WriteFile(path, []byte(markers[i]), 0600); err != nil {
			t.Fatal(err)
		}
		providers[i] = fixtureProvider(t, ctx, entry, path)
	}
	start := func(i, j int) {
		t.Helper()
		d, err := transport.NewDevice(l.Addr().String(), configs[i])
		if err != nil {
			t.Fatal(err)
		}
		dc, stop := context.WithCancel(ctx)
		dd := make(chan error, 1)
		go func() { dd <- d.Run(dc, providers[j].ServeWork) }()
		t.Cleanup(func() {
			stop()
			select {
			case <-dd:
			case <-time.After(5 * time.Second):
				t.Error("device leaked")
			}
		})
	}
	reject := func(i int) {
		t.Helper()
		d, err := transport.NewDevice(l.Addr().String(), configs[i])
		if err != nil {
			t.Fatal(err)
		}
		attempt, stop := context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		// An unadmitted credential must fail handshake, not establish a session
		// that merely happens to end at our timeout.
		if err := d.RunOnce(attempt, providers[0].ServeWork); err == nil || attempt.Err() != nil {
			t.Fatalf("credential %d not rejected immediately: %v", i, err)
		}
		if _, ok := srv.Lookup(pins[i]); ok {
			t.Fatal("unapproved credential online")
		}
	}
	wait := func(i int) *transport.Session {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			if s, ok := srv.Lookup(pins[i]); ok {
				return s
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("credential not online")
		return nil
	}
	var history []gateway.DeviceBinding
	var active transport.Principal
	replace := func(a transport.Principal) {
		t.Helper()
		if active != (transport.Principal{}) && active != a {
			history = append(history, gateway.DeviceBinding{ID: "a", Principal: active})
		}
		retired, err := reg.ReplacePinSnapshot([]gateway.DeviceBinding{{ID: "a", Principal: a}, {ID: "b", Principal: pins[1]}}, history)
		if err != nil {
			t.Fatal(err)
		}
		active = a
		for _, p := range retired {
			srv.Disconnect(p)
		}
	}
	closed := func(s *transport.Session) {
		t.Helper()
		select {
		case <-s.Done():
		case <-time.After(time.Second):
			t.Fatal("old control session remained online")
		}
	}
	start(1, 1)
	other := wait(1)
	reject(0)
	client, err := mcp.NewClient(&mcp.Implementation{Name: "lifecycle", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: h.URL, HTTPClient: &http.Client{Transport: registryBearer("isolated-test")}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	read := func(i int, allow bool) {
		t.Helper()
		id := []string{"a", "b"}[i]
		r, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": id, "name": "read_file", "arguments": map[string]any{"path": paths[i]}}})
		if !allow {
			if err == nil && r != nil && !r.IsError {
				t.Fatal("disabled device callable")
			}
			return
		}
		b, _ := json.Marshal(r)
		if err != nil || r == nil || r.IsError || !strings.Contains(string(b), markers[i]) {
			t.Fatalf("read %s: %s %v", id, b, err)
		}
	}
	read(0, false)
	read(1, true)
	replace(pins[0])
	start(0, 0)
	old := wait(0)
	read(0, true)
	// Hold an actual active work stream across rotation; the provider waits
	// for its request frame. The server must close both control and work.
	work, err := old.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer work.Close()
	replace(pins[2])
	closed(old)
	_ = work.SetReadDeadline(time.Now().Add(time.Second))
	var buf [1]byte
	if _, err := work.Read(buf[:]); err == nil {
		t.Fatal("retired active work still readable")
	} else {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatal("retired active work timed out instead of closing")
		}
	}
	reject(0)
	start(2, 0)
	current := wait(2)
	read(0, true)
	read(1, true)
	replace(transport.Principal{})
	closed(current)
	reject(2)
	read(0, false)
	read(1, true)
	if s, ok := srv.Lookup(pins[1]); !ok || s != other {
		t.Fatal("unrelated device was disconnected")
	}
	if _, err := reg.ReplacePinSnapshot([]gateway.DeviceBinding{{ID: "a", Principal: pins[0]}, {ID: "b", Principal: pins[1]}}, history); err == nil {
		t.Fatal("revoked credential restored")
	}
	t.Log("unapproved certificate denied; approval, online rotation, active work closure, revocation, independent device unaffected")
}

func TestActiveCredentialExpiry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	sc, configs, pins := multiCredentials(t, 1, 5*time.Second)
	reg, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "a", Principal: pins[0]}}, []gateway.ConsumerGrant{{TokenHash: sha256.Sum256([]byte("Bearer test")), Devices: []string{"a"}}})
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
	sd := make(chan error, 1)
	go func() { sd <- srv.Serve(ctx, l) }()
	defer func() { cancel(); <-sd }()
	d, err := transport.NewDevice(l.Addr().String(), configs[0])
	if err != nil {
		t.Fatal(err)
	}
	dd := make(chan error, 1)
	go func() { dd <- d.RunOnce(ctx, func(c context.Context, n net.Conn) { <-c.Done() }) }()
	defer func() { cancel(); <-dd }()
	var s *transport.Session
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if candidate, ok := srv.Lookup(pins[0]); ok {
			s = candidate
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if s == nil {
		t.Fatal("short-lived credential failed to connect")
	}
	select {
	case <-s.Done():
	case <-ctx.Done():
		t.Fatal("live certificate did not expire")
	}
	if _, ok := srv.Lookup(pins[0]); ok {
		t.Fatal("expired control still online")
	}
	t.Log("certificate expiration closes active control without new handshake")
}
