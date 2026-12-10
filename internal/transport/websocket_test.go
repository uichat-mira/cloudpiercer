package transport

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReverseWebSocketTLS(t *testing.T) {
	p := makePKI(t)
	s, addr, cancelServer := startTestServer(t, p)
	defer cancelServer()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := httptest.NewTLSServer(WebSocketBridge(ctx, addr))
	defer h.Close()
	d, err := NewDevice("wss"+strings.TrimPrefix(h.URL, "https")+"/device", p.device)
	if err != nil {
		t.Fatal(err)
	}
	d.websocketClient = h.Client()
	done := make(chan error, 1)
	go func() {
		done <- d.RunOnce(ctx, func(_ context.Context, c net.Conn) {
			b, e := ReadFrame(c, PreAuthFrameSize)
			if e == nil {
				_ = WriteFrame(c, b, PreAuthFrameSize)
			}
		})
	}()
	session := waitSession(t, s, p.principal)
	for i := 0; i < 3; i++ {
		c, e := session.Open(ctx)
		if e != nil {
			t.Fatal(e)
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if e = WriteFrame(c, []byte("wss transport"), PreAuthFrameSize); e != nil {
			t.Fatal(e)
		}
		b, e := ReadFrame(c, PreAuthFrameSize)
		_ = c.Close()
		if e != nil || string(b) != "wss transport" {
			t.Fatalf("echo %q: %v", b, e)
		}
	}
	req, _ := http.NewRequest("GET", h.URL+"/device", nil)
	req.Header.Set("Origin", "https://untrusted.example")
	resp, e := h.Client().Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("origin status %d", resp.StatusCode)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("device leaked")
	}
}
