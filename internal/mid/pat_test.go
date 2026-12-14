package mid

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPATLifecycle(t *testing.T) {
	h := newLongGrant(t)
	if err := h.b.ensureGrant(context.Background(), h.g); err != nil {
		t.Fatal(err)
	}
	l := h.g.login
	req := PATRequest{Name: "Personal client", Days: 365, Devices: []string{"fixture"}}
	pins := h.b.policy.Snapshot(l.Subject, req.Devices)
	pat, err := h.b.issuePAT(context.Background(), l, req, pins, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pat.Token, patPrefix) || !pat.ExpiresAt.Equal(l.absoluteDeadline()) {
		t.Fatal("PAT type or absolute cap")
	}
	if h.protect(h.b, pat.Token) != 204 {
		t.Fatal("PAT did not authorize")
	}
	b := h.open()
	g := b.access[sha256.Sum256([]byte(pat.Token))]
	if g == nil || g.lastUsed.IsZero() {
		t.Fatal("PAT or last-used not restored")
	}
	data, err := os.ReadFile(b.grantStore.path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := b.grantStore.aead.Open(nil, nil, data, b.grantStore.aad)
	if err != nil || strings.Contains(string(raw), pat.Token) {
		t.Fatal("PAT plaintext persisted")
	}
	records := []grantRecord{}
	if json.Unmarshal(raw, &records) != nil {
		t.Fatal("invalid ledger")
	}
	if len(records) != 2 {
		t.Fatal("PAT and OAuth do not share one ledger")
	}
	if err := b.RevokeAuthorization("account-other", pat.ID); !errors.Is(err, ErrAuthorizationNotFound) {
		t.Fatal("foreign revoke accepted")
	}
	next, err := b.issuePAT(context.Background(), g.login, req, pins, g)
	if err != nil || next.Token == pat.Token {
		t.Fatal("PAT replacement failed", err)
	}
	b = h.open()
	if h.protect(b, pat.Token) != 401 || h.protect(b, next.Token) != 204 || h.protect(b, h.access) != 204 {
		t.Fatal("replacement affected wrong grant")
	}
	g = b.access[sha256.Sum256([]byte(next.Token))]
	// Controlled upstream expiry: persist before restarting and invoke the
	// same static credential; no downstream refresh token is required.
	b.mu.Lock()
	g.login.ExpiresAt = time.Now().Add(-time.Second)
	if err := b.saveGrantChange(g, g); err != nil {
		b.mu.Unlock()
		t.Fatal(err)
	}
	b.mu.Unlock()
	h.f.edit(func(f *longIssuerFixture) { f.expiry = g.login.ExpiresAt })
	b = h.open()
	if h.protect(b, next.Token) != 204 {
		t.Fatal("PAT failed across MID access expiry")
	}
	b = h.open()
	g = b.access[sha256.Sum256([]byte(next.Token))]
	b.mu.Lock()
	g.accessExpiry = time.Now().Add(-time.Second)
	if err := b.saveGrantChange(g, g); err != nil {
		b.mu.Unlock()
		t.Fatal(err)
	}
	b.mu.Unlock()
	b = h.open()
	if h.protect(b, next.Token) != 401 {
		t.Fatal("expired PAT restored")
	}
}
