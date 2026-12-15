package mid

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
)

type longIssuerFixture struct {
	mu                     sync.Mutex
	access, refresh        string
	expiry, idle, absolute time.Time
	revision               int64
	readsUnavailable       bool
	readProxyStatus        int
	refreshStatus          int
	exchanges              int
	requests               int
}

func (f *longIssuerFixture) edit(fn func(*longIssuerFixture)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}
func (f *longIssuerFixture) exchangeCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.exchanges }
func (f *longIssuerFixture) requestCount() int  { f.mu.Lock(); defer f.mu.Unlock(); return f.requests }

func fixtureToken(prefix string) string {
	return prefix + "." + randomValue()[:22] + "." + randomValue()
}

func (f *longIssuerFixture) serve(t *testing.T, w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	const origin = "https://piercer.example"
	const appID = "app-long-fixture"
	identity := func() appIdentity {
		return appIdentity{Issuer: Issuer, Subject: "account-a", Audience: origin + "/oauth-client", AppID: appID, ExpiresAt: f.expiry}
	}
	switch r.URL.Path {
	case "/v1/oauth/token":
		f.exchanges++
		if r.Method != "POST" || r.ParseForm() != nil || len(r.PostForm) != 3 || r.PostForm.Get("grant_type") != "refresh_token" ||
			r.PostForm.Get("client_id") != origin+"/oauth-client" || r.PostForm.Get("refresh_token") != f.refresh {
			t.Error("unexpected upstream refresh contract or replay")
			jsonReply(w, map[string]any{"error": map[string]string{"code": "OAUTH_INVALID_GRANT"}}, 400)
			return
		}
		if f.refreshStatus == 500 {
			jsonReply(w, map[string]any{"error": map[string]string{"code": "OAUTH_INTERNAL_ERROR"}}, 500)
			return
		}
		if f.refreshStatus == 400 {
			jsonReply(w, map[string]any{"error": map[string]string{"code": "OAUTH_INVALID_GRANT"}}, 400)
			return
		}
		f.access, f.refresh = fixtureToken("mas_v1"), fixtureToken("mar_v1")
		f.expiry = time.Now().Add(time.Hour).UTC().Truncate(time.Second)
		f.idle = minTime(time.Now().Add(90*24*time.Hour).UTC().Truncate(time.Second), f.absolute)
		if f.refreshStatus == 502 {
			http.Error(w, "response lost after commit", 502)
			return
		}
		jsonReply(w, applicationToken{appIdentity: identity(), AccessToken: f.access, TokenType: "Bearer", ExpiresIn: 3600, Scope: "offline_access",
			RefreshToken: f.refresh, RefreshExpiresAt: f.idle, RefreshAbsoluteExpiresAt: f.absolute}, 200)
	case "/v1/oauth/application-session", "/v1/oauth/application-session/services":
		if f.readProxyStatus != 0 {
			http.Error(w, "proxy unavailable", f.readProxyStatus)
			return
		}
		if f.readsUnavailable {
			http.Error(w, "fixture outage", 503)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+f.access || !f.expiry.After(time.Now()) {
			w.WriteHeader(401)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "OAUTH_REAUTH_REQUIRED"}})
			return
		}
		if r.URL.Path == "/v1/oauth/application-session" {
			jsonReply(w, identity(), 200)
			return
		}
		services := []any{}
		if f.revision > 0 {
			services = append(services, map[string]any{"appId": appID, "serviceId": ServiceID, "resource": origin + "/mcp", "scopes": []string{Scope}, "revision": f.revision, "manifestRevision": 1})
		}
		jsonReply(w, map[string]any{"services": services}, 200)
	default:
		t.Error("unexpected MID endpoint")
		http.NotFound(w, r)
	}
}

type longGrantHarness struct {
	f                         *longIssuerFixture
	open                      func() *Broker
	b                         *Broker
	g                         *grant
	clientID, access, refresh string
}

func newLongGrant(t *testing.T) longGrantHarness {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	f := &longIssuerFixture{access: fixtureToken("mas_v1"), refresh: fixtureToken("mar_v1"),
		expiry: now.Add(-time.Second), idle: now.Add(90 * 24 * time.Hour), absolute: now.Add(365 * 24 * time.Hour), revision: 1}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.serve(t, w, r) }))
	t.Cleanup(server.Close)
	app, err := NewApplication("app-long-fixture", "https://piercer.example", server.URL, base64.RawURLEncoding.EncodeToString(make([]byte, 32)), 1, func(s string) bool { return s == "account-a" })
	if err != nil {
		t.Fatal(err)
	}
	app.http = server.Client()
	pin := sha256.Sum256([]byte("fixture-device"))
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	policy := DelegationPolicy{
		Devices:  func(string) []string { return []string{"fixture"} },
		Handler:  func(string, []string) http.Handler { return h },
		Snapshot: func(string, []string) map[string][32]byte { return map[string][32]byte{"fixture": pin} },
		Restore: func(s string, pins map[string][32]byte) http.Handler {
			if s == "account-a" && pins["fixture"] == pin {
				return h
			}
			return nil
		},
	}
	dir := filepath.Join(t.TempDir(), "private")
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
		t.Cleanup(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			for g := range b.grants {
				g.cancel()
			}
		})
		return b
	}
	b := open()
	c := &client{id: "cp_cl_" + randomValue(), name: "fixture", method: "none", kind: "web", redirects: []string{"https://client.example/callback"}, refresh: true, lastUsed: now}
	b.clients[c.id] = c
	if err := b.saveClients(); err != nil {
		t.Fatal(err)
	}
	l := Login{Subject: "account-a", ExpiresAt: f.expiry, token: f.access, refresh: f.refresh, refreshExpiresAt: f.idle, refreshAbsoluteExpiresAt: f.absolute, serviceRevision: 1}
	ctx, cancel := context.WithDeadline(context.Background(), l.absoluteDeadline())
	g := &grant{id: randomValue(), pins: policy.Snapshot("account-a", nil), client: c, login: l, handler: h, ctx: ctx, cancel: cancel}
	b.grants[g] = true
	issued, err := b.mint(g)
	if err != nil {
		t.Fatal(err)
	}
	access, refresh := issued["access_token"].(string), issued["refresh_token"].(string)
	// The stored access is deliberately past its upstream expiry: this
	// represents an existing consent after downtime, not a new login.
	b = open()
	g = b.refresh[sha256.Sum256([]byte(refresh))]
	if g == nil {
		t.Fatal("long grant was discarded at upstream access expiry")
	}
	return longGrantHarness{f: f, open: open, b: b, g: g, clientID: c.id, access: access, refresh: refresh}
}

func (h longGrantHarness) rotate(b *Broker, refresh string) (int, string, string) {
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {h.clientID}, "refresh_token": {refresh}, "resource": {b.resource()}}
	r := httptest.NewRequest("POST", b.app.origin+"/token", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	b.token(w, r)
	var out struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out.Access, out.Refresh
}
func (h longGrantHarness) protect(b *Broker, access string) int {
	r := httptest.NewRequest("GET", b.resource(), nil)
	r.Header.Set("Authorization", "Bearer "+access)
	w := httptest.NewRecorder()
	b.Protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) })).ServeHTTP(w, r)
	return w.Code
}

func TestLongGrantSurvivesExpiryConcurrentRefreshRestartAndReplay(t *testing.T) {
	h := newLongGrant(t)
	oldMID := h.f.refresh
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- h.b.ensureGrant(context.Background(), h.g) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if h.f.exchangeCount() != 1 || h.g.login.refresh == oldMID {
		t.Fatal("upstream refresh was not single flight")
	}
	raw, err := os.ReadFile(h.b.grantStore.path)
	if err != nil || strings.Contains(string(raw), oldMID) || strings.Contains(string(raw), h.g.login.refresh) {
		t.Fatal("credential plaintext or unreadable store")
	}
	b := h.open()
	if h.protect(b, h.access) != 204 {
		t.Fatal("access could not recover after restart")
	}
	refresh := h.refresh
	var access string
	for i := 0; i < 70; i++ {
		status, a, next := h.rotate(b, refresh)
		if status != 200 || next == "" || next == refresh {
			t.Fatalf("rotation %d failed: %d", i, status)
		}
		access, refresh = a, next
		if i == 34 {
			b = h.open()
		}
	}
	b = h.open()
	if h.protect(b, access) != 204 {
		t.Fatal("long grant failed after >64 rotations and restart")
	}
	if status, _, _ := h.rotate(b, h.refresh); status != 400 {
		t.Fatal("old downstream refresh replay was accepted")
	}
	b = h.open()
	if h.protect(b, access) != 401 {
		t.Fatal("replayed family restored after restart")
	}
	if status, _, _ := h.rotate(b, refresh); status != 400 {
		t.Fatal("current refresh survived family replay")
	}
}

func TestLongGrantTransientFailuresAndAmbiguousRotation(t *testing.T) {
	t.Run("transaction failure retry and read outage", func(t *testing.T) {
		h := newLongGrant(t)
		h.f.edit(func(f *longIssuerFixture) { f.refreshStatus = 500 })
		if status, _, _ := h.rotate(h.b, h.refresh); status != 503 {
			t.Fatal(status)
		}
		b := h.open()
		g := b.refresh[sha256.Sum256([]byte(h.refresh))]
		if g == nil || g.refreshPending {
			t.Fatal("explicit rollback consumed local grant")
		}
		h.f.edit(func(f *longIssuerFixture) { f.refreshStatus = 0 })
		status, access, refresh := h.rotate(b, h.refresh)
		if status != 200 {
			t.Fatal(status)
		}
		h.f.edit(func(f *longIssuerFixture) { f.readsUnavailable = true })
		if h.protect(b, access) != 503 {
			t.Fatal("read outage reported permanent token failure")
		}
		if status, _, _ := h.rotate(b, refresh); status != 503 {
			t.Fatal(status)
		}
		h.f.edit(func(f *longIssuerFixture) { f.readsUnavailable = false })
		h.f.edit(func(f *longIssuerFixture) { f.readProxyStatus = 403 })
		if h.protect(b, access) != 503 {
			t.Fatal("proxy 403 incorrectly revoked grant")
		}
		h.f.edit(func(f *longIssuerFixture) { f.readProxyStatus = 0 })
		b = h.open()
		if h.protect(b, access) != 204 {
			t.Fatal("transient read outage deleted grant")
		}
		if status, _, _ := h.rotate(b, refresh); status != 200 {
			t.Fatal(status)
		}
	})
	t.Run("ambiguous upstream commit survives restart without blind replay", func(t *testing.T) {
		h := newLongGrant(t)
		h.f.edit(func(f *longIssuerFixture) { f.refreshStatus = 502 })
		if status, _, _ := h.rotate(h.b, h.refresh); status != 503 {
			t.Fatal(status)
		}
		b := h.open()
		h.f.edit(func(f *longIssuerFixture) { f.refreshStatus = 0 })
		if status, _, _ := h.rotate(b, h.refresh); status != 400 {
			t.Fatal(status)
		}
		if h.f.exchangeCount() != 1 {
			t.Fatal("ambiguous upstream credential was reused")
		}
	})
	t.Run("authoritative invalid grant", func(t *testing.T) {
		h := newLongGrant(t)
		h.f.edit(func(f *longIssuerFixture) { f.refreshStatus = 400 })
		if status, _, _ := h.rotate(h.b, h.refresh); status != 400 {
			t.Fatal(status)
		}
		if len(h.open().grants) != 0 {
			t.Fatal("invalid family recovered")
		}
	})
}

func TestLongGrantServiceRegrantDoesNotResurrectConsent(t *testing.T) {
	h := newLongGrant(t)
	if err := h.b.ensureGrant(context.Background(), h.g); err != nil {
		t.Fatal(err)
	}
	h.f.edit(func(f *longIssuerFixture) { f.revision = 2 }) // revoke and subsequently grant again, without an intervening broker read
	if err := h.b.ensureGrant(context.Background(), h.g); !errors.Is(err, errGrantInvalid) {
		t.Fatal(err)
	}
	if len(h.open().grants) != 0 {
		t.Fatal("old consent restored after service revision changed")
	}
}

func TestLongGrantConnectionFailureBeforeSendCanRetry(t *testing.T) {
	h := newLongGrant(t)
	original := h.b.app.http.Transport
	broken := original.(*http.Transport).Clone()
	broken.DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("fixture dial failure")
	}
	h.b.app.http.Transport = broken
	if status, _, _ := h.rotate(h.b, h.refresh); status != 503 {
		t.Fatal(status)
	}
	if h.f.exchangeCount() != 0 {
		t.Fatal("fixture unexpectedly delivered request")
	}
	h.b.app.http.Transport = original
	b := h.open()
	g := b.refresh[sha256.Sum256([]byte(h.refresh))]
	if g == nil || g.refreshPending {
		t.Fatal("unsent request invalidated grant")
	}
	if status, _, _ := h.rotate(b, h.refresh); status != 200 {
		t.Fatal(status)
	}
}
