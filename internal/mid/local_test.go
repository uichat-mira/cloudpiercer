package mid

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
)

func TestLocalCredentialLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := secretfile.Mkdir(dir); err != nil {
		t.Fatal(err)
	}
	const origin = "https://local.example"
	const password = "fixture password"
	app, err := NewLocalApplication(origin, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = app.local.Create("alice", password, true); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	app.Register(mux)
	for _, path := range []string{ProofPath, ManifestPath, CallbackPath} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", origin+path, nil))
		if w.Code != 404 {
			t.Fatal(path, w.Code)
		}
	}
	var login Login
	w := httptest.NewRecorder()
	app.beginOAuth(w, httptest.NewRequest("GET", origin+"/authorize", nil), true, true, func(_ http.ResponseWriter, _ *http.Request, l Login) { login = l })
	cookie := w.Result().Cookies()[0]
	post := func(from string) int {
		r := httptest.NewRequest("POST", origin+"/auth/local", strings.NewReader(url.Values{"username": {"alice"}, "password": {password}}.Encode()))
		r.AddCookie(cookie)
		r.Header.Set("Origin", from)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if post("https://other.example") != 403 || post(origin) != 200 || post(origin) != 403 || login.Subject == "" {
		t.Fatal("login flow")
	}
	pin := sha256.Sum256([]byte("fixture-device"))
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	policy := DelegationPolicy{
		Devices:  func(string) []string { return []string{"fixture"} },
		Handler:  func(string, []string) http.Handler { return handler },
		Snapshot: func(string, []string) map[string][32]byte { return map[string][32]byte{"fixture": pin} },
		Restore: func(subject string, pins map[string][32]byte) http.Handler {
			if subject == login.Subject && pins["fixture"] == pin {
				return handler
			}
			return nil
		},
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
	b.Register(mux)
	request := func(path string, form url.Values, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if form != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		if form != nil {
			r.Header.Set("Origin", origin)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s got %d", path, w.Code)
		}
		return w
	}
	verifier := randomValue()
	digest := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {c.id}, "redirect_uri": {c.redirects[0]}, "response_type": {"code"}, "state": {"test"}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}}
	start := request("/authorize?"+q.Encode(), nil, nil, 200)
	signed := request("/auth/local", url.Values{"username": {"alice"}, "password": {password}}, start.Result().Cookies()[0], 303)
	loc, e := signed.Result().Location()
	if e != nil {
		t.Fatal(e)
	}
	consentCookie := signed.Result().Cookies()[1]
	view := request(loc.RequestURI(), nil, consentCookie, 200)
	proof := regexp.MustCompile(`name="proof" value="([A-Za-z0-9_-]{43})"`).FindStringSubmatch(view.Body.String())
	if len(proof) != 2 {
		t.Fatal("missing proof")
	}
	approve := request(consentPath, url.Values{"flow": {loc.Query().Get("flow")}, "proof": {proof[1]}, "decision": {"allow"}, "device": {"fixture"}}, consentCookie, 200)
	callback, e := url.Parse(strings.TrimPrefix(approve.Header().Get("Refresh"), "0; url="))
	if e != nil || callback.Query().Get("code") == "" {
		t.Fatal("missing code")
	}
	token := request("/token", url.Values{"client_id": {c.id}, "redirect_uri": {c.redirects[0]}, "code": {callback.Query().Get("code")}, "code_verifier": {verifier}, "grant_type": {"authorization_code"}}, nil, 200)
	var issued map[string]any
	if err := json.Unmarshal(token.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	pat, err := b.IssuePAT(login.Subject, PATRequest{Name: "test", Days: 0, Devices: []string{"fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	h := longGrantHarness{clientID: c.id}
	app, err = NewLocalApplication(origin, dir)
	if err != nil {
		t.Fatal(err)
	}
	b = open()
	code, access, refresh := h.rotate(b, issued["refresh_token"].(string))
	if code != 200 || h.protect(b, access) != 204 || h.protect(b, pat.Token) != 204 || h.protect(b, "unknown") != 401 {
		t.Fatal("restart or refresh failed", code)
	}
	for _, disable := range []bool{true, false} {
		if err = app.local.Disable(login.Subject, disable); err != nil {
			t.Fatal(err)
		}
		if h.protect(b, pat.Token) != 401 || h.protect(b, access) != 401 {
			t.Fatal("stale credential")
		}
	}
	if code, _, _ := h.rotate(open(), refresh); code == 200 {
		t.Fatal("stale refresh")
	}
}
