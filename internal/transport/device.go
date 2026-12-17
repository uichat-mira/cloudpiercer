package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
)

// Device opens outbound control and work streams only. It does not enroll devices
// or define authorization. Handler is a local capability adapter, never a remote dial target.
type Device struct {
	address         string
	config          *tls.Config
	websocketClient *http.Client
	controlObserver func(bool)
}

func NewDevice(address string, config *tls.Config) (*Device, error) {
	if address == "" || config == nil || config.InsecureSkipVerify || (len(config.Certificates) == 0 && config.GetClientCertificate == nil) {
		return nil, errors.New("address, verified server TLS and client credential required")
	}
	cfg := config.Clone()
	cfg.MinVersion = tls.VersionTLS13
	d := &Device{address: address, config: cfg}
	if strings.HasPrefix(address, "wss://") {
		u, err := url.Parse(address)
		if err != nil || u.Host == "" || u.User != nil || u.Path != "/device" || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("invalid WSS device endpoint")
		}
		if cfg.ServerName == "" {
			cfg.ServerName = u.Hostname()
		}
		// Do not silently inherit ambient HTTP proxy routing for device tunnels.
		// Like the MCP smoke client, connect directly to the configured endpoint.
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.Proxy = nil
		d.websocketClient = &http.Client{Transport: base, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return d, nil
}

// SetControlObserver installs an optional local-only observer before Run.
// True means the authenticated Server acknowledged the control stream or a
// heartbeat; false means no verified control stream is currently held.
func (d *Device) SetControlObserver(observer func(bool)) { d.controlObserver = observer }

func (d *Device) reportControl(connected bool) {
	if d.controlObserver != nil {
		d.controlObserver(connected)
	}
}

func (d *Device) dial(ctx context.Context) (*tls.Conn, error) {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	var c *tls.Conn
	if d.websocketClient != nil {
		ws, _, err := websocket.Dial(ctx, d.address, &websocket.DialOptions{HTTPClient: d.websocketClient})
		if err != nil {
			return nil, err
		}
		raw := websocket.NetConn(parent, ws, websocket.MessageBinary)
		c = tls.Client(raw, d.config)
		if err := c.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, err
		}
	} else {
		dialer := tls.Dialer{Config: d.config}
		raw, err := dialer.DialContext(ctx, "tcp", d.address)
		if err != nil {
			return nil, err
		}
		c = raw.(*tls.Conn)
	}
	if _, err := peerPrincipal(c); err != nil {
		_ = c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(handshakeTimeout))
	return c, nil
}

// RunOnce maintains one control session and closes all workers on disconnect.
// The handler must respect cancellation and return when its stream closes.
func (d *Device) RunOnce(ctx context.Context, handler func(context.Context, net.Conn)) error {
	if handler == nil {
		return errors.New("work handler required")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d.reportControl(false)
	c, err := d.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	info := deviceinfo.Local()
	if err := writeMessage(c, message{Type: "control", Info: &info}); err != nil {
		return err
	}
	m, err := readMessage(c)
	if err != nil {
		return err
	}
	if err := validateReady(m, "", ""); err != nil {
		return err
	}
	id := m.Session
	_ = c.SetDeadline(time.Time{})
	slots := make(chan struct{}, maxWork)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	d.reportControl(true)
	defer d.reportControl(false)
	for {
		_ = c.SetReadDeadline(time.Now().Add(heartbeatTimeout))
		m, err := readMessage(c)
		if err != nil {
			return err
		}
		switch m.Type {
		case "ping":
			if m.Session != "" || m.Request != "" {
				return ErrProtocol
			}
			_ = c.SetWriteDeadline(time.Now().Add(handshakeTimeout))
			if err := writeMessage(c, message{Type: "pong"}); err != nil {
				return err
			}
			_ = c.SetWriteDeadline(time.Time{})
			d.reportControl(true)
		case "open":
			if m.Session != id || m.Request == "" {
				return ErrProtocol
			}
			select {
			case slots <- struct{}{}:
			default:
				continue
			}
			wg.Add(1)
			go func(m message) {
				defer wg.Done()
				defer func() { <-slots }()
				if err := d.work(ctx, m, handler); err != nil && ctx.Err() == nil {
					slog.Debug("work stream failed", "error", err)
				}
			}(m)
		default:
			return ErrProtocol
		}
	}
}

func (d *Device) work(ctx context.Context, m message, handler func(context.Context, net.Conn)) error {
	c, err := d.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if err := writeMessage(c, message{Type: "work", Session: m.Session, Request: m.Request}); err != nil {
		return err
	}
	ready, err := readMessage(c)
	if err != nil {
		return err
	}
	if err := validateReady(ready, m.Session, m.Request); err != nil {
		return err
	}
	if err := c.SetDeadline(time.Time{}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	handler(ctx, c)
	return nil
}

// Run reconnects after disconnection with bounded jittered backoff.
// A healthy session resets the backoff. No work request is automatically replayed.
func (d *Device) Run(ctx context.Context, handler func(context.Context, net.Conn)) error {
	if handler == nil {
		return errors.New("work handler required")
	}
	delay := time.Second
	for {
		started := time.Now()
		err := d.RunOnce(ctx, handler)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Warn("control session disconnected", "error", err)
		if time.Since(started) >= heartbeatTimeout {
			delay = time.Second
		}
		timer := time.NewTimer(delay + rand.N(time.Second))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		delay = min(delay*2, 30*time.Second)
	}
}
