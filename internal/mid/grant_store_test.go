package mid

import (
	"context"
	"crypto/sha256"
	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGrantStoreAtomicCommit(t *testing.T) {
	app := &Application{origin: "https://fixture.invalid", appID: "app-fixture"}
	pin := sha256.Sum256([]byte("fixture-device"))
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	policy := DelegationPolicy{
		Devices:  func(string) []string { return []string{"fixture"} },
		Handler:  func(string, []string) http.Handler { return handler },
		Snapshot: func(string, []string) map[string][32]byte { return map[string][32]byte{"fixture": pin} },
		Restore: func(subject string, pins map[string][32]byte) http.Handler {
			if subject == "account-a" && pins["fixture"] == pin {
				return handler
			}
			return nil
		},
	}
	dir := filepath.Join(t.TempDir(), "private-state")
	if err := secretfile.Mkdir(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "oauth-clients.json")
	open := func() *Broker {
		t.Helper()
		b, err := NewPersistentBroker(app, policy, path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := open()
	c := &client{id: "cp_cl_" + randomValue(), name: "fixture", method: "none", kind: "web", redirects: []string{"https://client.invalid/callback"}, refresh: true, lastUsed: time.Now()}
	b.clients[c.id] = c
	if err := b.saveClients(); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), expires)
	defer cancel()
	login := Login{Subject: "account-a", ExpiresAt: expires, token: "mas_v1." + strings.Repeat("a", 22) + "." + strings.Repeat("b", 43)}
	g := &grant{id: randomValue(), pins: map[string][32]byte{"fixture": pin}, client: c, login: login, ctx: ctx, cancel: cancel, handler: handler}
	b.grants[g] = true
	issued, err := b.mint(g)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(b.grantStore.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{login.token, issued["access_token"].(string), issued["refresh_token"].(string)} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("plaintext credential in store")
		}
	}
	for _, p := range []string{"oauth-grants.bin", "oauth-grants.key"} {
		if err := secretfile.CheckPrivate(filepath.Join(dir, p)); err != nil {
			t.Fatal("private mode", err)
		}
	}
	oldPath := b.grantStore.path
	b.grantStore.path = filepath.Join(dir, "missing", "grants.bin")
	oldAccess, oldRefresh := g.access, g.refresh
	if _, err = b.mint(g); err == nil || g.access != oldAccess || g.refresh != oldRefresh || len(g.spent) != 0 {
		t.Fatal("failed rotation changed live grant")
	}
	if err = b.removeGrant(g); err == nil || !b.grants[g] {
		t.Fatal("failed revoke was acknowledged")
	}
	b.grantStore.path = oldPath
	b = open()
	g = b.refresh[oldRefresh]
	if g == nil || b.access[oldAccess] != g || len(g.spent) != 0 {
		t.Fatal("failed mutation changed persisted state")
	}
	rotated, err := b.mint(g)
	if err != nil || rotated["refresh_token"] == issued["refresh_token"] {
		t.Fatal("rotation", err)
	}
	b = open()
	if b.refresh[oldRefresh] != nil || b.access[oldAccess] != nil || b.spentRefresh[oldRefresh] == nil {
		t.Fatal("rotation not recovered")
	}
	g = b.spentRefresh[oldRefresh]
	if err = b.removeGrant(g); err != nil {
		t.Fatal(err)
	}
	b = open()
	if len(b.grants) != 0 || len(b.access) != 0 || len(b.refresh) != 0 || len(b.spentRefresh) != 0 {
		t.Fatal("revoked grant restored")
	}
	// Authenticated encryption refuses corrupted data rather than silently
	// starting with an apparently valid but inconsistent grant registry.
	raw, err = os.ReadFile(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 1
	if err = os.WriteFile(oldPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewPersistentBroker(app, policy, path); err == nil {
		t.Fatal("tampered store accepted")
	}
}
