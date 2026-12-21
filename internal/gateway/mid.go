package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"slices"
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
	external map[string]ConsumerGrant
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

// NewLocalRegistry shares account routing but accepts only Broker credentials.
func NewLocalRegistry() *MIDRegistry { return &MIDRegistry{registry: newOwnedDeviceRegistry()} }

// NewOwnedMIDRegistry requires verified MID service credentials and an
// authoritative durable binding snapshot. No terminal whitelist is consulted.
func NewOwnedMIDRegistry(v *mid.Verifier) (*MIDRegistry, error) {
	if v == nil {
		return nil, errors.New("MID verifier required")
	}
	return &MIDRegistry{registry: newOwnedDeviceRegistry(), verifier: v}, nil
}

type ownedMIDContextKey struct{}

func ownedPrincipal(ctx context.Context) mid.Principal {
	p, _ := ctx.Value(ownedMIDContextKey{}).(mid.Principal)
	return p
}

func (m *MIDRegistry) Registry() *Registry { return m.registry }

// MID mode has no standalone bearer dispatch path. Every request verifies
// its short ticket, then selects exactly one preconfigured principal policy.
func (m *MIDRegistry) Handler(lookup lookupFunc, proxy bool, challenge ...string) http.Handler {
	unauthorizedChallenge := `Bearer error="invalid_token"`
	if len(challenge) > 0 {
		unauthorizedChallenge = challenge[0] + `, error="invalid_token"`
	}

	handlers := make(map[midIdentity]http.Handler, len(m.grants))
	for id, g := range m.grants {
		s := m.registry.multiServer(g, lookup, rand.Text())
		handlers[id] = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: proxy, PropagateRequestCancellation: true})
	}
	var ownedHandler http.Handler
	if m.registry.AccountOwned() {
		// Stable for each verified account/terminal across ticket refresh, but
		// isolated across terminals and server generations. No unbounded cache.
		seed := rand.Text()
		s := m.registry.routedServer(lookup,
			func(ctx context.Context) []string { return m.registry.ownedDevices(ownedPrincipal(ctx).AccountID) },
			func(ctx context.Context, id string) (transport.Principal, bool) {
				return m.registry.ownedPin(ownedPrincipal(ctx).AccountID, id)
			},
			func(ctx context.Context) string {
				p := ownedPrincipal(ctx)
				return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%q:%q", seed, p.AccountID, p.DeviceID))))
			})
		ownedHandler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: proxy, PropagateRequestCancellation: true})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		auth := r.Header.Values("Authorization")
		unauthorized := func() {
			w.Header().Set("WWW-Authenticate", unauthorizedChallenge)
			http.Error(w, "unauthorized", 401)
		}
		if m.verifier == nil || len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") {
			unauthorized()
			return
		}
		principal, err := m.verifier.Verify(strings.TrimPrefix(auth[0], "Bearer "), time.Now())
		if err != nil {
			unauthorized()
			return
		}
		handler := handlers[midIdentity{principal.AccountID, principal.DeviceID}]
		if ownedHandler != nil {
			handler = ownedHandler
			r = r.WithContext(context.WithValue(r.Context(), ownedMIDContextKey{}, principal))
		}
		if handler == nil {
			http.Error(w, "resource not authorized", 403)
			return
		}
		ctx, cancel := context.WithDeadline(r.Context(), principal.ExpiresAt)
		defer cancel()
		if r.Method == "POST" {
			r.Body = http.MaxBytesReader(w, r.Body, transport.MaxRequestFrameSize)
		}
		handler.ServeHTTP(w, r.WithContext(ctx))
	})
}

// External grants are separate from first-party terminal grants. Configure
// once at startup; no implicit union of a user's terminal privileges.
type ExternalGrant struct {
	AccountID string
	Devices   []string
}

func (m *MIDRegistry) ConfigureExternal(grants []ExternalGrant) error {
	if m.registry.AccountOwned() && len(grants) != 0 {
		return errors.New("static external grants not permitted in account-owned mode")
	}
	external := make(map[string]ConsumerGrant, len(grants))
	for _, g := range grants {
		if g.AccountID == "" || len(g.AccountID) > 128 || strings.TrimSpace(g.AccountID) != g.AccountID {
			return errors.New("invalid external account")
		}
		if _, ok := external[g.AccountID]; ok {
			return errors.New("duplicate external account")
		}
		devices, err := m.registry.grantedDevices(g.Devices)
		if err != nil {
			return err
		}
		external[g.AccountID] = ConsumerGrant{Devices: devices}
	}
	m.external = external
	return nil
}
func (m *MIDRegistry) DelegationPolicy(lookup lookupFunc, proxy bool) (mid.DelegationPolicy, bool) {
	if m.registry.AccountOwned() {
		snapshot := func(subject string, devices []string) map[string][32]byte {
			pins, ok := m.registry.delegatedPins(subject, devices)
			if !ok {
				return nil
			}
			out := make(map[string][32]byte, len(pins))
			for id, pin := range pins {
				out[id] = [32]byte(pin)
			}
			return out
		}
		restore := func(subject string, pins map[string][32]byte) http.Handler {
			if len(pins) == 0 || !validAccount(subject) {
				return nil
			}
			for id, pin := range pins {
				if !validID.MatchString(id) || pin == ([32]byte{}) {
					return nil
				}
			}
			// Stored pins record issuance. Each request resolves current ownership and credentials.
			owner := rand.Text()
			s := m.registry.routedServer(lookup,
				func(context.Context) []string { return m.registry.ownedDevices(subject) },
				func(_ context.Context, id string) (transport.Principal, bool) {
					return m.registry.ownedPin(subject, id)
				},
				func(context.Context) string { return owner })
			return delegatedHandler(s, proxy)
		}
		return mid.DelegationPolicy{
			AccountWide: true,
			Devices:     m.registry.ownedDevices,
			Handler: func(subject string, devices []string) http.Handler {
				return restore(subject, snapshot(subject, devices))
			},
			Snapshot: snapshot, Restore: restore,
		}, true
	}
	if len(m.external) == 0 {
		return mid.DelegationPolicy{}, false
	}
	return mid.DelegationPolicy{
		Devices: func(subject string) []string { return append([]string(nil), m.external[subject].Devices...) },
		Handler: func(subject string, devices []string) http.Handler {
			g, ok := m.external[subject]
			if !ok || len(devices) == 0 {
				return nil
			}
			for _, id := range devices {
				if !slices.Contains(g.Devices, id) {
					return nil
				}
			}
			g.Devices = append([]string(nil), devices...)
			s := m.registry.multiServer(g, lookup, rand.Text())
			return delegatedHandler(s, proxy)
		},
	}, true
}

func delegatedHandler(s *mcp.Server, proxy bool) http.Handler {
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: proxy, PropagateRequestCancellation: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			r.Body = http.MaxBytesReader(w, r.Body, transport.MaxRequestFrameSize)
		}
		h.ServeHTTP(w, r)
	})
}
