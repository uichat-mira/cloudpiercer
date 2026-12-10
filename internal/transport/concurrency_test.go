package transport_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

type captureRPC struct {
	token string
	ids   chan string
}

func (c captureRPC) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == "POST" && r.Body != nil {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body.Close()
		r = r.Clone(r.Context())
		r.Body = io.NopCloser(bytes.NewReader(body))
		var msg struct {
			Method string
			ID     json.RawMessage
		}
		if json.Unmarshal(body, &msg) == nil && msg.Method == "tools/call" {
			c.ids <- string(msg.ID)
		}
	}
	return registryBearer(c.token).RoundTrip(r)
}

// The upstream tool is controlled solely to produce deterministic progress
// and observe cancellation. All SDK/HTTP/mTLS/work-stream paths are real.
func TestConcurrentProgressCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sc, devCfg, pin := credentials(t)
	reg, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "device", Principal: pin}}, []gateway.ConsumerGrant{
		{TokenHash: sha256.Sum256([]byte("Bearer a")), Devices: []string{"device"}},
		{TokenHash: sha256.Sum256([]byte("Bearer b")), Devices: []string{"device"}},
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
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, l) }()
	defer func() { cancel(); <-done }()
	h := httptest.NewServer(reg.Handler(srv.Lookup, false, false))
	defer h.Close()

	p := &gateway.Provider{Generation: "test-generation", Allowed: map[string]bool{"observe": true}}
	entered := make(chan string, 2)
	upstreamCanceled := make(chan string, 2)
	release := make(chan struct{})
	us := mcp.NewServer(&mcp.Implementation{Name: "deterministic-upstream", Version: "1"}, nil)
	us.AddTool(&mcp.Tool{Name: "observe", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"label": map[string]any{"type": "string"}}, "required": []string{"label"}}}, func(c context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			Label string `json:"label"`
		}
		if err := json.Unmarshal(r.Params.Arguments, &args); err != nil {
			return nil, err
		}
		tok := r.Params.GetProgressToken()
		if tok == nil {
			return nil, errors.New("missing upstream progress token")
		}
		if err := r.Session.NotifyProgress(c, &mcp.ProgressNotificationParams{ProgressToken: tok, Progress: 1, Total: 2, Message: args.Label}); err != nil {
			return nil, err
		}
		entered <- args.Label
		select {
		case <-c.Done():
			upstreamCanceled <- args.Label
			return nil, c.Err()
		case <-release:
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: args.Label}}}, nil
		}
	})
	a, b := mcp.NewInMemoryTransports()
	ss, err := us.Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	p.Session, err = mcp.NewClient(&mcp.Implementation{Name: "bridge-upstream", Version: "1"}, &mcp.ClientOptions{ProgressNotificationHandler: p.OnProgress}).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Session.Close()
	d, err := transport.NewDevice(l.Addr().String(), devCfg)
	if err != nil {
		t.Fatal(err)
	}
	deviceDone := make(chan error, 1)
	go func() { deviceDone <- d.Run(ctx, p.ServeWork) }()
	defer func() { cancel(); <-deviceDone }()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, ok := srv.Lookup(pin); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("device not online")
		}
		time.Sleep(5 * time.Millisecond)
	}
	ids := make(chan string, 4)
	connect := func(token string) (*mcp.ClientSession, chan *mcp.ProgressNotificationParams) {
		t.Helper()
		progress := make(chan *mcp.ProgressNotificationParams, 4)
		c := mcp.NewClient(&mcp.Implementation{Name: "consumer-" + token, Version: "1"}, &mcp.ClientOptions{ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) { progress <- r.Params }})
		s, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: h.URL, HTTPClient: &http.Client{Transport: captureRPC{token: token, ids: ids}}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
		if err != nil {
			t.Fatal(err)
		}
		return s, progress
	}
	ca, pa := connect("a")
	defer ca.Close()
	cb, pb := connect("b")
	defer cb.Close()
	ac, stopA := context.WithCancel(ctx)
	defer stopA()
	type outcome struct {
		r   *mcp.CallToolResult
		err error
	}
	da, db := make(chan outcome, 1), make(chan outcome, 1)
	run := func(c context.Context, s *mcp.ClientSession, label string, out chan outcome) {
		params := &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": "device", "name": "observe", "arguments": map[string]any{"label": label}}}
		params.SetProgressToken("same-token")
		r, e := s.CallTool(c, params)
		out <- outcome{r, e}
	}
	go run(ac, ca, "A", da)
	go run(ctx, cb, "B", db)
	for range 2 {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("upstream calls not both entered")
		}
	}
	firstID, secondID := <-ids, <-ids
	if firstID == "" || firstID != secondID {
		t.Fatalf("expected duplicate independent JSON-RPC IDs, got %q and %q", firstID, secondID)
	}
	for _, v := range []struct {
		ch    chan *mcp.ProgressNotificationParams
		label string
	}{{pa, "A"}, {pb, "B"}} {
		select {
		case n := <-v.ch:
			if n.Message != v.label || n.ProgressToken != "same-token" {
				t.Fatalf("progress crossed consumers: %+v", n)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("progress missing for %s", v.label)
		}
	}
	stopA()
	select {
	case label := <-upstreamCanceled:
		if label != "A" {
			t.Fatalf("wrong upstream canceled: %s", label)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not reach upstream")
	}
	select {
	case v := <-da:
		if v.err == nil {
			t.Fatal("canceled caller returned success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled caller stuck")
	}
	select {
	case v := <-db:
		t.Fatalf("B finished before release: %+v", v)
	default:
	}
	close(release)
	select {
	case v := <-db:
		if v.err != nil || v.r == nil || v.r.IsError {
			t.Fatalf("B failed: %+v", v)
		}
		raw, _ := json.Marshal(v.r)
		if !strings.Contains(string(raw), "B") {
			t.Fatal("B result mismatch")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("B stuck")
	}
	select {
	case label := <-upstreamCanceled:
		t.Fatalf("unexpected cancel: %s", label)
	default:
	}
	t.Log("identical downstream progress tokens, independent upstream streams, cancellation reaches only A, B completes")
}
