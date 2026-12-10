package gateway

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

// MIDGrant is an explicit resource policy, not a new identity provider.
// DeviceID refers to the consuming MID terminal, not the controlled computer.
type MIDGrant struct {
	AccountID string
	DeviceID  string
	Devices   []string
}
type midIdentity struct{ account, device string }
type MIDRegistry struct {
	registry *Registry
	verifier *mid.Verifier
	grants   map[midIdentity]ConsumerGrant
}

func NewMIDRegistry(bindings []DeviceBinding, grants []MIDGrant, v *mid.Verifier) (*MIDRegistry, error) {
	if v == nil || len(grants) == 0 {
		return nil, errors.New("explicit MID verifier and grants required")
	}
	r, err := newDeviceRegistry(bindings)
	if err != nil {
		return nil, err
	}
	m := &MIDRegistry{registry: r, verifier: v, grants: map[midIdentity]ConsumerGrant{}}
	for _, g := range grants {
		if g.AccountID == "" || g.DeviceID == "" || len(g.AccountID) > 128 || len(g.DeviceID) > 128 || strings.TrimSpace(g.AccountID) != g.AccountID || strings.TrimSpace(g.DeviceID) != g.DeviceID {
			return nil, errors.New("invalid MID identity")
		}
		id := midIdentity{g.AccountID, g.DeviceID}
		if _, ok := m.grants[id]; ok {
			return nil, errors.New("duplicate MID grant")
		}
		devices, err := r.grantedDevices(g.Devices)
		if err != nil {
			return nil, err
		}
		m.grants[id] = ConsumerGrant{Devices: devices}
	}
	return m, nil
}
func (m *MIDRegistry) Registry() *Registry { return m.registry }

// MID mode has no standalone bearer dispatch path. Every request verifies
// its short ticket, then selects exactly one preconfigured principal policy.
func (m *MIDRegistry) Handler(lookup lookupFunc, proxy bool) http.Handler {
	handlers := make(map[midIdentity]http.Handler, len(m.grants))
	for id, g := range m.grants {
		s := m.registry.multiServer(g, lookup, rand.Text())
		handlers[id] = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: proxy, PropagateRequestCancellation: true})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		auth := r.Header.Values("Authorization")
		unauthorized := func() {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			http.Error(w, "unauthorized", 401)
		}
		if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") {
			unauthorized()
			return
		}
		principal, err := m.verifier.Verify(strings.TrimPrefix(auth[0], "Bearer "), time.Now())
		if err != nil {
			unauthorized()
			return
		}
		handler := handlers[midIdentity{principal.AccountID, principal.DeviceID}]
		if handler == nil {
			http.Error(w, "resource not authorized", 403)
			return
		}
		ctx, cancel := context.WithDeadline(r.Context(), principal.ExpiresAt)
		defer cancel()
		if r.Method == "POST" {
			r.Body = http.MaxBytesReader(w, r.Body, transport.MaxFrameSize)
		}
		handler.ServeHTTP(w, r.WithContext(ctx))
	})
}
