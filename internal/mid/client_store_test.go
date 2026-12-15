package mid

import (
	"encoding/json"
	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDurableDCRRegistration(t *testing.T) {
	app := &Application{origin: "https://piercer.example", appID: "app-fixture"}
	policy := DelegationPolicy{Devices: func(string) []string { return nil }, Handler: func(string, []string) http.Handler { return nil }}
	dir := filepath.Join(t.TempDir(), "private-state")
	if err := secretfile.Mkdir(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "oauth-clients.json")
	newBroker := func() *Broker {
		t.Helper()
		b, err := NewDurableBroker(app, policy, path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := newBroker()
	register := func(b *Broker) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", app.origin+"/register", strings.NewReader("{\"client_name\":\"fixture\",\"redirect_uris\":[\"https://client.example/callback\"],\"token_endpoint_auth_method\":\"client_secret_post\",\"grant_types\":[\"authorization_code\",\"refresh_token\"]}"))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		b.ServeHTTP(w, req)
		return w
	}
	w := register(b)
	if w.Code != 201 {
		t.Fatalf("registration: %d %s", w.Code, w.Body)
	}
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	id, secret := result["client_id"].(string), result["client_secret"].(string)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatal("raw client secret persisted")
	}
	if err := secretfile.CheckPrivate(path); err != nil {
		t.Fatal("client store must be private", err)
	}
	b.clients[id].lastUsed = time.Now().Add(-24 * time.Hour)
	b.cleanup()
	if b.clients[id] == nil {
		t.Fatal("idle client lost")
	}
	if err := b.saveClients(); err != nil {
		t.Fatal(err)
	}
	b = newBroker()
	b.cleanup()
	c := b.clients[id]
	if c == nil || !c.refresh || c.redirects[0] != "https://client.example/callback" {
		t.Fatal("client metadata lost on restart")
	}
	req := httptest.NewRequest("POST", app.origin+"/token", nil)
	if b.authenticate(req, url.Values{"client_id": {id}, "client_secret": {secret}}) != c {
		t.Fatal("restored client authentication failed")
	}
	if b.authenticate(req, url.Values{"client_id": {id}, "client_secret": {"wrong"}}) != nil {
		t.Fatal("wrong client secret accepted")
	}
	if len(b.grants) != 0 || len(b.access) != 0 || len(b.refresh) != 0 {
		t.Fatal("registration restore must not resurrect a user grant")
	}
	other := &Application{origin: app.origin, appID: "other-app"}
	if _, err := NewDurableBroker(other, policy, path); err == nil {
		t.Fatal("cross-instance store accepted")
	}
	b.clientPath = filepath.Join(dir, "missing-parent", "clients.json")
	n := len(b.clients)
	if w := register(b); w.Code != 503 || len(b.clients) != n {
		t.Fatal("failed persistence issued registration")
	}
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewDurableBroker(app, policy, path); err == nil {
		t.Fatal("invalid store silently reset")
	}
}

func TestConsentCookieDiagnostics(t *testing.T) {
	b, err := NewBroker(&Application{origin: "https://fixture.invalid"}, DelegationPolicy{
		Devices: func(string) []string { return nil }, Handler: func(string, []string) http.Handler { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, query, cookie, reason string }{
		{"GET", "", "", "consent_flow_invalid"},
		{"GET", "?flow=" + strings.Repeat("a", 43), "", "consent_session_missing"},
		{"POST", "", "", "consent_expired"},
		{"POST", "", consentCookiePrefix + strings.Repeat("a", 43) + "=a; " + consentCookiePrefix + strings.Repeat("a", 43) + "=b", "consent_session_duplicate"},
	} {
		req := httptest.NewRequest(tc.method, "https://fixture.invalid/oauth/consent"+tc.query, strings.NewReader("proof="+strings.Repeat("b", 43)+"&flow="+strings.Repeat("a", 43)+"&decision=deny"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", b.app.origin)
		if tc.cookie != "" {
			req.Header.Set("Cookie", tc.cookie)
		}
		w := httptest.NewRecorder()
		b.ServeHTTP(w, req)
		if w.Code != 403 || !strings.Contains(w.Body.String(), tc.reason) {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body)
		}
	}
}
