package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"
)

type testPKI struct {
	server, device, other *tls.Config
	principal             Principal
}

func makePKI(t *testing.T) testPKI {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	issue := func(serial int64, usage x509.ExtKeyUsage) tls.Certificate {
		p, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
		der, err := x509.CreateCertificate(rand.Reader, leaf, root, p, key)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{der, caDER}, PrivateKey: k}
	}
	server := issue(2, x509.ExtKeyUsageServerAuth)
	device := issue(3, x509.ExtKeyUsageClientAuth)
	other := issue(4, x509.ExtKeyUsageClientAuth)
	cfg := func(c tls.Certificate) *tls.Config {
		return &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{c}, MinVersion: tls.VersionTLS13}
	}
	return testPKI{server: &tls.Config{Certificates: []tls.Certificate{server}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert}, device: cfg(device), other: cfg(other), principal: sha256.Sum256(device.Certificate[0])}
}

func startTestServer(t *testing.T, p testPKI) (*Server, string, context.CancelFunc) {
	t.Helper()
	s, err := NewServer(p.server)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	})
	return s, l.Addr().String(), cancel
}

func waitSession(t *testing.T, s *Server, p Principal) *Session {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if session, ok := s.Lookup(p); ok {
			return session
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("session not registered")
	return nil
}

func TestReverseConcurrentTLS(t *testing.T) {
	p := makePKI(t)
	s, addr, _ := startTestServer(t, p)
	d, err := NewDevice(addr, p.device)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- d.RunOnce(ctx, func(_ context.Context, c net.Conn) {
			data, err := ReadFrame(c, PreAuthFrameSize)
			if err == nil {
				_ = WriteFrame(c, data, PreAuthFrameSize)
			}
		})
	}()
	session := waitSession(t, s, p.principal)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := session.Open(ctx)
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			payload := []byte(fmt.Sprintf("request %d", i))
			if err := WriteFrame(c, payload, PreAuthFrameSize); err != nil {
				t.Error(err)
				return
			}
			got, err := ReadFrame(c, PreAuthFrameSize)
			if err != nil || !bytes.Equal(got, payload) {
				t.Errorf("got %q: %v", got, err)
			}
		}()
	}
	wg.Wait()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("device leaked")
	}
	select {
	case <-session.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("control did not close")
	}
	if _, err := session.Open(context.Background()); !errors.Is(err, ErrOffline) {
		t.Fatalf("offline: %v", err)
	}
}

func rawDial(t *testing.T, addr string, cfg *tls.Config) *tls.Conn {
	t.Helper()
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", addr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func rawControl(t *testing.T, s *Server, addr string, p testPKI) (*tls.Conn, *Session) {
	t.Helper()
	c := rawDial(t, addr, p.device)
	if err := writeMessage(c, message{Type: "control"}); err != nil {
		t.Fatal(err)
	}
	m, err := readMessage(c)
	if err != nil || validateReady(m, "", "") != nil {
		t.Fatalf("control ready: %v %v", m, err)
	}
	session := waitSession(t, s, p.principal)
	if session.id != m.Session {
		t.Fatal("wrong session")
	}
	return c, session
}

type openResult struct {
	c   net.Conn
	err error
}

func request(t *testing.T, ctx context.Context, s *Session, ctl net.Conn) (message, <-chan openResult) {
	t.Helper()
	result := make(chan openResult, 1)
	go func() { c, err := s.Open(ctx); result <- openResult{c, err} }()
	m, err := readMessage(ctl)
	if err != nil || m.Type != "open" {
		t.Fatalf("open request: %v %v", m, err)
	}
	return m, result
}

func expectRejected(t *testing.T, c net.Conn, m message) {
	t.Helper()
	if err := writeMessage(c, m); err != nil {
		return
	}
	if got, err := readMessage(c); err == nil {
		t.Fatalf("unexpected accepted message: %+v", got)
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatalf("peer did not reject before deadline: %v", err)
	}
}

func TestWorkBindingAndReplay(t *testing.T) {
	p := makePKI(t)
	s, addr, _ := startTestServer(t, p)
	ctl, session := rawControl(t, s, addr, p)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m, result := request(t, ctx, session, ctl)
	m.Type = "work"
	// A distinct, valid credential cannot claim another credential's work.
	expectRejected(t, rawDial(t, addr, p.other), m)
	wrong := m
	wrong.Session = "different session"
	expectRejected(t, rawDial(t, addr, p.device), wrong)
	c := rawDial(t, addr, p.device)
	if err := writeMessage(c, m); err != nil {
		t.Fatal(err)
	}
	ack, err := readMessage(c)
	if err != nil || validateReady(ack, m.Session, m.Request) != nil {
		t.Fatalf("work ack: %v %v", ack, err)
	}
	r := <-result
	if r.err != nil {
		t.Fatal(r.err)
	}
	defer r.c.Close()
	expectRejected(t, rawDial(t, addr, p.device), m)
	expectRejected(t, rawDial(t, addr, p.device), message{Type: "control"})
	// Raw streams preserve data after TLS half-close, instead of closing both ways.
	if _, err := c.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	if err := c.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	_ = r.c.SetDeadline(time.Now().Add(2 * time.Second))
	data, err := io.ReadAll(r.c)
	if err != nil || string(data) != "request" {
		t.Fatalf("read %q %v", data, err)
	}
	if _, err := r.c.Write([]byte("reply")); err != nil {
		t.Fatal(err)
	}
	if err := r.c.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	data, err = io.ReadAll(c)
	if err != nil || string(data) != "reply" {
		t.Fatalf("reply %q %v", data, err)
	}
}

func TestCanceledAndDisconnectedWork(t *testing.T) {
	p := makePKI(t)
	s, addr, _ := startTestServer(t, p)
	ctl, session := rawControl(t, s, addr, p)
	ctx, cancel := context.WithCancel(context.Background())
	m, result := request(t, ctx, session, ctl)
	cancel()
	if r := <-result; !errors.Is(r.err, context.Canceled) {
		t.Fatalf("cancel: %v", r.err)
	}
	m.Type = "work"
	expectRejected(t, rawDial(t, addr, p.device), m)
	m, result = request(t, context.Background(), session, ctl)
	m.Type = "work"
	c := rawDial(t, addr, p.device)
	if err := writeMessage(c, m); err != nil {
		t.Fatal(err)
	}
	if _, err := readMessage(c); err != nil {
		t.Fatal(err)
	}
	r := <-result
	if r.err != nil {
		t.Fatal(r.err)
	}
	defer r.c.Close()
	_ = ctl.Close()
	select {
	case <-session.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("session did not close")
	}
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Fatal("work survived disconnect")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("work was not closed")
	}
}

func TestTLSRequired(t *testing.T) {
	p := makePKI(t)
	_, addr, _ := startTestServer(t, p)
	bad := p.server.Clone()
	bad.ClientAuth = tls.NoClientCert
	if _, err := NewServer(bad); err == nil {
		t.Fatal("insecure server accepted")
	}
	badClient := p.device.Clone()
	badClient.InsecureSkipVerify = true
	if _, err := NewDevice(addr, badClient); err == nil {
		t.Fatal("insecure client accepted")
	}
	noCert := p.device.Clone()
	noCert.Certificates = nil
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", addr, noCert)
	if err == nil {
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		expectRejected(t, c, message{Type: "control"})
	}
	raw, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(2 * time.Second))
	expectRejected(t, raw, message{Type: "control"})
}

func TestWorkCapacityAndRelease(t *testing.T) {
	p := makePKI(t)
	s, addr, _ := startTestServer(t, p)
	ctl, session := rawControl(t, s, addr, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	results := make([]<-chan openResult, 0, maxWork)
	for range maxWork {
		_, result := request(t, ctx, session, ctl)
		results = append(results, result)
	}
	if _, err := session.Open(ctx); !errors.Is(err, ErrBusy) {
		t.Fatalf("capacity: %v", err)
	}
	cancel()
	for _, result := range results {
		if r := <-result; !errors.Is(r.err, context.Canceled) {
			t.Fatalf("cancel: %v", r.err)
		}
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	_, result := request(t, ctx2, session, ctl)
	cancel2()
	if r := <-result; !errors.Is(r.err, context.Canceled) {
		t.Fatalf("capacity not released: %v", r.err)
	}
}

func TestDeviceReconnect(t *testing.T) {
	p := makePKI(t)
	s, addr, _ := startTestServer(t, p)
	d, err := NewDevice(addr, p.device)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- d.Run(ctx, func(_ context.Context, c net.Conn) { _, _ = c.Write([]byte("ok")) })
	}()
	first := waitSession(t, s, p.principal)
	first.Close()
	var second *Session
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if next, ok := s.Lookup(p.principal); ok && next != first {
			second = next
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if second == nil || second.id == first.id {
		t.Fatal("new control session not established")
	}
	c, err := second.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	got, err := io.ReadAll(c)
	if err != nil || string(got) != "ok" {
		t.Fatalf("reconnected work: %q %v", got, err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reconnect loop did not stop")
	}
}
