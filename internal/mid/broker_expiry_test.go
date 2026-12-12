package mid

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDelegatedCredentialExpiry(t *testing.T) {
	b, err := NewBroker(&Application{origin: "https://fixture.invalid"}, DelegationPolicy{
		Devices: func(string) []string { return nil },
		Handler: func(string, []string) http.Handler { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	c := &client{id: "fixture-client", method: "none", refresh: true, lastUsed: time.Now()}
	b.clients[c.id] = c
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	access := accessPrefix + "fixture"
	refresh := refreshPrefix + "fixture"
	g := &grant{client: c, ctx: ctx, cancel: cancel, access: sha256.Sum256([]byte(access)), refresh: sha256.Sum256([]byte(refresh)), accessExpiry: time.Now().Add(-time.Second)}
	g.handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("expired delegated token reached resource") })
	b.grants[g] = true
	b.access[g.access] = g
	b.refresh[g.refresh] = g
	h := b.Protect(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("expired delegated token fell back to first party") }))
	check := func() {
		t.Helper()
		req := httptest.NewRequest("GET", b.resource(), nil)
		req.Header.Set("Authorization", "Bearer "+access)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), "invalid_token") {
			t.Fatalf("expired credential: %d", w.Code)
		}
	}
	check()
	// An expired upstream session must also deny a locally unexpired token.
	g.accessExpiry = time.Now().Add(time.Minute)
	cancel()
	check()
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {c.id}, "refresh_token": {refresh}, "resource": {b.resource()}}
	req := httptest.NewRequest("POST", b.app.origin+"/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	b.ServeHTTP(w, req)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_grant") {
		t.Fatalf("expired grant refresh: %d %s", w.Code, w.Body.String())
	}
}
