package transport

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestDeviceControlObserver(t *testing.T) {
	p := makePKI(t)
	s, addr, _ := startTestServer(t, p)
	d, err := NewDevice(addr, p.device)
	if err != nil {
		t.Fatal(err)
	}
	observed := make(chan bool, 8)
	d.SetControlObserver(func(online bool) { observed <- online })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.RunOnce(ctx, func(context.Context, net.Conn) {}) }()
	expect := func(want bool) {
		t.Helper()
		select {
		case got := <-observed:
			if got != want {
				t.Fatalf("control=%t, want %t", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("missing control observation")
		}
	}
	expect(false)
	expect(true)
	waitSession(t, s, p.principal)
	cancel()
	expect(false)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("device did not stop")
	}
}
