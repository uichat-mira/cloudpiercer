package transport

import (
	"context"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// WebSocketBridge carries the existing authenticated TLS byte stream through
// an HTTP reverse proxy. It exposes only a fixed local transport listener.
func WebSocketBridge(ctx context.Context, target string) http.Handler {
	slots := make(chan struct{}, maxConnections)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "transport busy", http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("Origin") != "" {
			http.Error(w, "browser origins are not supported", http.StatusForbidden)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		stream := websocket.NetConn(ctx, c, websocket.MessageBinary)
		defer stream.Close()
		d := net.Dialer{Timeout: handshakeTimeout}
		raw, err := d.DialContext(ctx, "tcp", target)
		if err != nil {
			return
		}
		defer raw.Close()
		stop := context.AfterFunc(ctx, func() { _ = raw.Close(); _ = stream.Close() })
		defer stop()
		done := make(chan struct{}, 2)
		go func() { _, _ = io.Copy(raw, stream); done <- struct{}{} }()
		go func() { _, _ = io.Copy(stream, raw); done <- struct{}{} }()
		<-done
		_ = raw.Close()
		_ = stream.SetDeadline(time.Now())
		_ = stream.Close()
		<-done
	})
}
