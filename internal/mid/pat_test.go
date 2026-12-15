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

	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
)

func TestPATLifecycle(t *testing.T) {
	h := newLongGrant(t)
	if err := h.b.ensureGrant(context.Background(), h.g); err != nil {
		t.Fatal(err)
	}
	l := h.g.login
	req := PATRequest{Name: "Personal client", Days: 365, Devices: []string{"fixture"}}
	pat, err := h.b.IssuePAT(l.Subject, req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pat.Token, patPrefix) || time.Until(pat.ExpiresAt) < 364*24*time.Hour {
		t.Fatal("PAT type or independently selected expiry")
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
	records, err := decodeGrantRecords(raw)
	if err != nil {
		t.Fatal("invalid ledger", err)
	}
	var oldReader []grantRecord
	if json.Unmarshal(raw, &oldReader) == nil {
		t.Fatal("pre-decoupling reader would silently discard independent PAT")
	}
	if len(records) != 2 {
		t.Fatal("PAT and OAuth do not share one ledger")
	}
	if err := b.RevokeAuthorization("account-other", pat.ID); !errors.Is(err, ErrAuthorizationNotFound) {
		t.Fatal("foreign revoke accepted")
	}
	next, err := b.IssuePAT(l.Subject, PATRequest{ReplaceID: pat.ID})
	if err != nil || next.Token == pat.Token {
		t.Fatal("PAT replacement failed", err)
	}
	b = h.open()
	if h.protect(b, pat.Token) != 401 || h.protect(b, next.Token) != 204 || h.protect(b, h.access) != 204 {
		t.Fatal("replacement affected wrong grant")
	}
	// A PAT keeps only the local owner identity, not any MID credentials.
	g = b.access[sha256.Sum256([]byte(next.Token))]
	if g.login.token != "" || g.login.refresh != "" || g.login.serviceRevision != 0 {
		t.Fatal("PAT still depends on a user session")
	}
	before := h.f.requestCount()
	h.f.edit(func(f *longIssuerFixture) {
		f.expiry = time.Now().Add(-time.Hour)
		f.idle = time.Now().Add(-time.Minute)
		f.absolute = time.Now().Add(-time.Second)
		f.readsUnavailable = true
	})
	b = h.open()
	if h.protect(b, next.Token) != 204 || h.f.requestCount() != before {
		t.Fatal("PAT failed across MID expiry or tried to refresh the user session")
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

func TestPATPermanentWithoutIdentityProvider(t *testing.T) {
	h := newLongGrant(t)
	// Already authenticated owner; the issuer does not even need a valid
	// MID token. The authentication adapter has completed its own work.
	subject := "account-a"
	h.f.edit(func(f *longIssuerFixture) {
		f.readsUnavailable = true
		f.refreshStatus = 500
		f.revision = 0
	})
	before := h.f.requestCount()
	pat, err := h.b.IssuePAT(subject, PATRequest{Name: "permanent", Days: 0, Devices: []string{"fixture"}})
	if err != nil || !pat.ExpiresAt.IsZero() {
		t.Fatal("permanent issuance failed", err)
	}
	b := h.open()
	g := b.access[sha256.Sum256([]byte(pat.Token))]
	if g == nil {
		t.Fatal("permanent PAT lost at restart")
	}
	if _, ok := g.ctx.Deadline(); ok {
		t.Fatal("permanent grant has a deadline")
	}
	if h.protect(b, pat.Token) != 204 {
		t.Fatal("MID failure interrupted PAT")
	}
	if _, err := b.IssuePAT("account-other", PATRequest{ReplaceID: pat.ID}); !errors.Is(err, ErrAuthorizationNotFound) {
		t.Fatal("foreign replacement allowed", err)
	}
	next, err := b.IssuePAT(subject, PATRequest{ReplaceID: pat.ID})
	if err != nil || next.Token == pat.Token || !next.ExpiresAt.IsZero() {
		t.Fatal("offline replacement failed", err)
	}
	b = h.open()
	if h.protect(b, pat.Token) != 401 || h.protect(b, next.Token) != 204 {
		t.Fatal("rotation not atomic")
	}
	if err := b.RevokeAuthorization(subject, next.ID); err != nil {
		t.Fatal(err)
	}
	if h.protect(h.open(), next.Token) != 401 {
		t.Fatal("revoked PAT restored")
	}
	if h.f.requestCount() != before {
		t.Fatal("PAT contacted MID")
	}
}

func TestPATLegacyMigration(t *testing.T) {
	h := newLongGrant(t)
	if err := h.b.ensureGrant(context.Background(), h.g); err != nil {
		t.Fatal(err)
	}
	l := h.g.login
	token := patPrefix + randomValue()
	expiry := time.Now().Add(7 * 24 * time.Hour)
	pins := h.b.policy.Snapshot(l.Subject, []string{"fixture"})
	ctx, cancel := context.WithDeadline(context.Background(), expiry)
	g := &grant{id: randomValue(), patName: "legacy", patDays: 7, pins: pins, login: l, handler: h.b.policy.Restore(l.Subject, pins), ctx: ctx, cancel: cancel, access: sha256.Sum256([]byte(token)), accessExpiry: expiry}
	// Serialize a deployed v1 record, with its old upstream credentials.
	legacy := grantRecord{ID: g.id, PATName: g.patName, PATDays: g.patDays, Subject: l.Subject, Session: l.token,
		ExpiresAt: l.ExpiresAt, AccessExpiry: expiry, MIDRefresh: l.refresh, MIDRefreshExpiry: l.refreshExpiresAt,
		MIDAbsolute: l.refreshAbsoluteExpiresAt, ServiceRevision: l.serviceRevision, Pins: pins, Access: g.access}
	legacyRaw, err := json.Marshal([]grantRecord{legacy})
	if err != nil {
		t.Fatal(err)
	}
	if err := secretfile.Write(h.b.grantStore.path, h.b.grantStore.aead.Seal(nil, nil, legacyRaw, h.b.grantStore.aad)); err != nil {
		t.Fatal(err)
	}
	h.f.edit(func(f *longIssuerFixture) { f.readsUnavailable = true; f.refreshStatus = 500 })
	before := h.f.requestCount()
	defer cancel()
	b := h.open()
	migrated := b.access[g.access]
	if migrated == nil || migrated.id != g.id || !migrated.accessExpiry.Equal(expiry) || migrated.login.token != "" || migrated.login.refresh != "" || migrated.login.serviceRevision != 0 {
		t.Fatal("legacy grant not migrated intact")
	}
	if h.protect(b, token) != 204 || h.f.requestCount() != before {
		t.Fatal("existing token lost after migration")
	}
	if err := b.RevokeAuthorization(l.Subject, g.id); err != nil {
		t.Fatal(err)
	}
	if h.protect(h.open(), token) != 401 {
		t.Fatal("revoked migrated token survived restart")
	}
}
