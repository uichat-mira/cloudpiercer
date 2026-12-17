package transport

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
)

const (
	handshakeTimeout  = 5 * time.Second
	heartbeatInterval = 15 * time.Second
	heartbeatTimeout  = 45 * time.Second
	openTimeout       = 10 * time.Second
	maxWork           = 16
	maxConnections    = 256
)

var (
	ErrOffline  = errors.New("control session offline")
	ErrBusy     = errors.New("transport capacity reached")
	ErrProtocol = errors.New("invalid reverse transport message")
)

type message struct {
	Info    *deviceinfo.Info `json:"device_info,omitempty"`
	Type    string           `json:"type"`
	Session string           `json:"session,omitempty"`
	Request string           `json:"request,omitempty"`
}

func readMessage(c net.Conn) (message, error) {
	var m message
	b, err := ReadFrame(c, PreAuthFrameSize)
	if err != nil {
		return m, err
	}
	err = json.Unmarshal(b, &m)
	return m, err
}
func writeMessage(c net.Conn, m message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return WriteFrame(c, b, PreAuthFrameSize)
}
func nonce() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Principal identifies a verified TLS credential, not an account or a stable device ID.
// Credential issuance and account/device bindings are owned outside transport.
type Principal [32]byte

func peerPrincipal(c *tls.Conn) (Principal, error) {
	state := c.ConnectionState()
	if state.Version != tls.VersionTLS13 || len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		return Principal{}, errors.New("verified TLS 1.3 peer required")
	}
	return sha256.Sum256(state.PeerCertificates[0].Raw), nil
}

// Server accepts only mutually authenticated TLS streams. The caller supplies
// its listener and trust configuration; it must authorize resource access before Open.
type Server struct {
	// OnDeviceInfo is set before Serve and only called for admitted controls.
	OnDeviceInfo func(Principal, deviceinfo.Info)
	config       *tls.Config
	mu           sync.Mutex
	sessions     map[Principal]*Session
	slots        chan struct{}
}

func NewServer(config *tls.Config) (*Server, error) {
	if config == nil || config.ClientAuth != tls.RequireAndVerifyClientCert || config.ClientCAs == nil {
		return nil, errors.New("mutual TLS client verification is required")
	}
	cfg := config.Clone()
	cfg.MinVersion = tls.VersionTLS13
	// A dynamic config could weaken the mandatory verification policy.
	if cfg.GetConfigForClient != nil {
		return nil, errors.New("dynamic TLS policy is unsupported")
	}
	return &Server{config: cfg, sessions: make(map[Principal]*Session), slots: make(chan struct{}, maxConnections)}, nil
}

// Serve owns listener until cancellation or an accept failure. All streams close
// before it returns. Call once per Server.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer l.Close()
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
		s.mu.Lock()
		for _, session := range s.sessions {
			session.Close()
		}
		s.mu.Unlock()
	}()
	for {
		raw, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		select {
		case s.slots <- struct{}{}:
		default:
			_ = raw.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := &limitedConn{Conn: tls.Server(raw, s.config), release: func() { <-s.slots }}
			s.handle(ctx, c)
		}()
	}
}

type limitedConn struct {
	*tls.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	var err error
	c.once.Do(func() { err = c.Conn.Close(); c.release() })
	return err
}

func (s *Server) Lookup(p Principal) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[p]
	if !ok || !session.ready {
		return nil, false
	}
	select {
	case <-session.done:
		return nil, false
	default:
		return session, true
	}
}

// Disconnect retires all streams of a verified credential. The registry
// must remove admission before calling it.
func (s *Server) Disconnect(p Principal) {
	s.mu.Lock()
	session := s.sessions[p]
	s.mu.Unlock()
	if session != nil {
		session.Close()
	}
}

func (s *Server) handle(ctx context.Context, c *limitedConn) {
	handedOff := false
	defer func() {
		if !handedOff {
			_ = c.Close()
		}
	}()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	_ = c.SetDeadline(time.Now().Add(handshakeTimeout))
	if err := c.HandshakeContext(ctx); err != nil {
		return
	}
	principal, err := peerPrincipal(c.Conn)
	if err != nil {
		return
	}
	m, err := readMessage(c)
	if err != nil {
		return
	}
	switch m.Type {
	case "control":
		if m.Session != "" || m.Request != "" {
			return
		}
		id, err := nonce()
		if err != nil {
			return
		}
		session := &Session{id: id, control: c, done: make(chan struct{}), pending: make(map[string]*pending), active: make(map[*workStream]struct{})}
		s.mu.Lock()
		// Recheck admission under the same lock used to disconnect retired
		// credentials; a handshake already in flight cannot reinsert one.
		if verify := s.config.VerifyConnection; verify != nil && verify(c.ConnectionState()) != nil {
			s.mu.Unlock()
			return
		}
		if _, exists := s.sessions[principal]; exists {
			s.mu.Unlock()
			return
		}
		// Reserve the principal without holding the registry lock across network I/O.
		s.sessions[principal] = session
		s.mu.Unlock()
		defer func() {
			session.Close()
			s.mu.Lock()
			if s.sessions[principal] == session {
				delete(s.sessions, principal)
			}
			s.mu.Unlock()
		}()
		if m.Info != nil && s.OnDeviceInfo != nil {
			s.OnDeviceInfo(principal, *m.Info)
		}
		if err := writeMessage(c, message{Type: "ready", Session: id}); err != nil {
			return
		}
		if err := c.SetDeadline(time.Time{}); err != nil {
			return
		}
		s.mu.Lock()
		session.ready = true
		s.mu.Unlock()
		// TLS checks expiry at handshake; also expire long-lived control
		// and associated work streams at the leaf's expiry.
		expire := time.AfterFunc(time.Until(c.ConnectionState().PeerCertificates[0].NotAfter), session.Close)
		defer expire.Stop()
		session.run()
	case "work":
		session, ok := s.Lookup(principal)
		if !ok || session.id != m.Session || m.Request == "" {
			return
		}
		handedOff = session.acceptWork(m.Request, c)
	}
}

type pending struct {
	ready   chan *workStream
	done    chan struct{}
	claimed bool
}
type Session struct {
	ready     bool // guarded by Server.mu; not visible to Lookup until handshake completes
	id        string
	control   net.Conn
	done      chan struct{}
	closeOnce sync.Once
	writeMu   sync.Mutex
	mu        sync.Mutex
	pending   map[string]*pending
	active    map[*workStream]struct{}
}

func (s *Session) Done() <-chan struct{} { return s.done }
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		close(s.done)
		_ = s.control.Close()
		s.mu.Lock()
		streams := make([]*workStream, 0, len(s.active))
		for c := range s.active {
			streams = append(streams, c)
		}
		s.mu.Unlock()
		for _, c := range streams {
			_ = c.Close()
		}
	})
}

func (s *Session) send(ctx context.Context, m message) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-s.done:
		return ErrOffline
	default:
	}
	deadline := time.Now().Add(handshakeTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = s.control.SetWriteDeadline(deadline)
	err := writeMessage(s.control, m)
	if err != nil {
		s.Close()
		return err
	}
	return s.control.SetWriteDeadline(time.Time{})
}

func (s *Session) run() {
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-s.done:
				return
			case <-ticker.C:
				if s.send(context.Background(), message{Type: "ping"}) != nil {
					s.Close()
					return
				}
			}
		}
	}()
	for {
		_ = s.control.SetReadDeadline(time.Now().Add(heartbeatTimeout))
		m, err := readMessage(s.control)
		if err != nil || m.Type != "pong" || m.Session != "" || m.Request != "" {
			return
		}
	}
}

// Open requests one work stream. Context bounds opening, not stream lifetime.
// Caller must close the returned stream; disconnect closes all session streams.
func (s *Session) Open(ctx context.Context) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, err := nonce()
	if err != nil {
		return nil, err
	}
	p := &pending{ready: make(chan *workStream), done: make(chan struct{})}
	s.mu.Lock()
	select {
	case <-s.done:
		s.mu.Unlock()
		return nil, ErrOffline
	default:
	}
	inflight := len(s.active)
	for _, entry := range s.pending {
		if !entry.claimed {
			inflight++
		}
	}
	if inflight >= maxWork {
		s.mu.Unlock()
		return nil, ErrBusy
	}
	s.pending[id] = p
	s.mu.Unlock()
	defer func() { close(p.done); s.mu.Lock(); delete(s.pending, id); s.mu.Unlock() }()
	if err := s.send(ctx, message{Type: "open", Session: s.id, Request: id}); err != nil {
		return nil, err
	}
	select {
	case c := <-p.ready:
		if err := ctx.Err(); err != nil {
			_ = c.Close()
			return nil, err
		}
		select {
		case <-s.done:
			_ = c.Close()
			return nil, ErrOffline
		default:
			return c, nil
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, ErrOffline
	}
}

func (s *Session) acceptWork(id string, c *limitedConn) bool {
	s.mu.Lock()
	p := s.pending[id]
	if p == nil || p.claimed {
		s.mu.Unlock()
		return false
	}
	select {
	case <-s.done:
		s.mu.Unlock()
		return false
	case <-p.done:
		s.mu.Unlock()
		return false
	default:
	}
	p.claimed = true
	w := &workStream{limitedConn: c, session: s}
	s.active[w] = struct{}{}
	s.mu.Unlock()
	// A claimed stream belongs to the session even if ready or handoff fails.
	if err := writeMessage(c, message{Type: "ready", Session: s.id, Request: id}); err != nil {
		_ = w.Close()
		return true
	}
	if err := c.SetDeadline(time.Time{}); err != nil {
		_ = w.Close()
		return true
	}
	select {
	case p.ready <- w:
	case <-p.done:
		_ = w.Close()
	case <-s.done:
		_ = w.Close()
	}
	return true
}

type workStream struct {
	*limitedConn
	session *Session
}

func (w *workStream) Close() error {
	err := w.limitedConn.Close()
	w.session.mu.Lock()
	delete(w.session.active, w)
	w.session.mu.Unlock()
	return err
}

func validateReady(m message, session, request string) error {
	if m.Type != "ready" || m.Session == "" || (session != "" && m.Session != session) || m.Request != request {
		return fmt.Errorf("%w: expected ready", ErrProtocol)
	}
	return nil
}
