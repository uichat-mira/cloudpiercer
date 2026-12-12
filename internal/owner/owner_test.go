package owner

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"golang.org/x/time/rate"
)

const origin = "https://piercer.example"
const password = "fixture-owner-password"
const changedPassword = "fixture-changed-password"

func fixture(t *testing.T) (*Controller, *mid.Application, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	secret := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	path := filepath.Join(dir, "registration-secret")
	if err := os.WriteFile(path, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	app, err := mid.NewApplication("app-test-owner", origin, "https://mid.example", secret, 1, func(s string) bool { return s == "mid-subject" })
	if err != nil {
		t.Fatal(err)
	}
	if err = app.BindRegistrationFile(path); err != nil {
		t.Fatal(err)
	}
	o, err := New(dir, origin, app)
	if err != nil {
		t.Fatal(err)
	}
	o.limiter = rate.NewLimiter(rate.Inf, 100)
	return o, app, secret
}

func request(h http.Handler, method, path, from string, v url.Values, c *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, origin+path, strings.NewReader(v.Encode()))
	if method == "POST" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", from)
	}
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func cookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	if w.Code != 303 {
		t.Fatalf("expected redirect got %d", w.Code)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == Cookie && c.MaxAge > 0 {
			if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
				t.Fatal("unsafe cookie")
			}
			return c
		}
	}
	t.Fatal("missing owner cookie")
	return nil
}
func proof(app *mid.Application, secret string) int {
	r := httptest.NewRequest("POST", origin+mid.ProofPath, strings.NewReader(fmt.Sprintf(`{"appId":"app-test-owner","appSecret":%q}`, secret)))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	return w.Code
}

func TestOwnerRegistrationLifecycle(t *testing.T) {
	o, app, original := fixture(t)
	bootstrap, err := os.ReadFile(o.bootstrapPath)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(bootstrap))
	get := func(p string, c *http.Cookie) *httptest.ResponseRecorder { return request(o, "GET", p, "", nil, c) }
	post := func(p string, v url.Values, c *http.Cookie) *httptest.ResponseRecorder {
		return request(o, "POST", p, origin, v, c)
	}
	w := get("/owner?utm_source=chatgpt.com", nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), token) || !strings.Contains(w.Body.String(), "初始化实例") {
		t.Fatal("public setup leaked or unavailable")
	}
	if w := get("/owner/application", nil); w.Code != 303 {
		t.Fatal("anonymous admin access")
	}
	if w := post("/owner/application/reveal", url.Values{"current": {password}}, nil); w.Code != 403 {
		t.Fatal("unauthenticated secret reveal")
	}
	form := url.Values{"bootstrap": {"wrong"}, "password": {password}, "confirm": {password}}
	if w := post("/owner/setup", form, nil); w.Code != 403 {
		t.Fatal("unauthorized setup")
	}
	form.Set("bootstrap", token)
	if w := request(o, "POST", "/owner/setup", "https://evil.example", form, nil); w.Code != 403 {
		t.Fatal("CSRF setup")
	}
	c := cookie(t, post("/owner/setup", form, nil))
	if _, err = os.Stat(o.bootstrapPath); !os.IsNotExist(err) {
		t.Fatal("bootstrap retained")
	}
	raw, err := os.ReadFile(o.path)
	if err != nil || strings.Contains(string(raw), password) {
		t.Fatal("password stored in clear")
	}
	if w := post("/owner/setup", form, nil); w.Code != 409 {
		t.Fatal("setup replay")
	}
	w = get("/owner/application", c)
	if w.Code != 200 || strings.Contains(w.Body.String(), original) || !strings.Contains(w.Body.String(), "app-test-owner") {
		t.Fatal("admin overview leak or missing")
	}
	if w := post("/owner/application/reveal", url.Values{"current": {"bad-password"}}, c); w.Code != 403 || strings.Contains(w.Body.String(), original) {
		t.Fatal("secret revealed without password")
	}
	w = post("/owner/application/reveal", url.Values{"current": {password}}, c)
	if w.Code != 200 || !strings.Contains(w.Body.String(), original) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("authorized reveal failed")
	}
	if proof(app, original) != 200 {
		t.Fatal("original registration failed")
	}
	rotate := url.Values{"current": {password}, "confirm": {"rotate"}}
	if w := request(o, "POST", "/owner/application/rotate", "https://evil.example", rotate, c); w.Code != 403 {
		t.Fatal("CSRF rotation")
	}
	w = post("/owner/application/rotate", rotate, c)
	updated, err := app.RegistrationSecret()
	if err != nil || updated == original || w.Code != 200 || !strings.Contains(w.Body.String(), updated) {
		t.Fatal("rotation failed")
	}
	if proof(app, original) != 403 || proof(app, updated) != 200 {
		t.Fatal("rotation proof not authoritative")
	}
	if app.Registration().AppID != "app-test-owner" {
		t.Fatal("app identity changed")
	}
	c2 := cookie(t, post("/owner/login", url.Values{"password": {password}}, nil))
	c3 := cookie(t, post("/owner/password", url.Values{"current": {password}, "password": {changedPassword}, "confirm": {changedPassword}}, c))
	for _, old := range []*http.Cookie{c, c2} {
		if w := get("/owner/application", old); w.Code != 303 {
			t.Fatal("old session survived password change")
		}
	}
	if w := get("/owner/application", c3); w.Code != 200 {
		t.Fatal("new session invalid")
	}
	if w := post("/owner/login", url.Values{"password": {password}}, nil); w.Code != 403 {
		t.Fatal("old password survived")
	}
	restarted, err := New(filepath.Dir(o.path), origin, app)
	if err != nil {
		t.Fatal(err)
	}
	if w := request(restarted, "GET", "/owner/application", "", nil, c3); w.Code != 303 {
		t.Fatal("old session survived restart")
	}
	rc := cookie(t, request(restarted, "POST", "/owner/login", origin, url.Values{"password": {changedPassword}}, nil))
	if w := request(restarted, "GET", "/owner/application", "", nil, rc); w.Code != 200 {
		t.Fatal("password did not persist")
	}
	if w := request(restarted, "POST", "/owner/logout", origin, nil, rc); w.Code != 303 {
		t.Fatal("logout failed")
	}
	if w := request(restarted, "GET", "/owner/application", "", nil, rc); w.Code != 303 {
		t.Fatal("logout did not revoke")
	}
	// A legacy binary reading the same canonical secret still sees the new value.
	reload, err := mid.NewApplication("app-test-owner", origin, "https://mid.example", updated, 1, func(string) bool { return true })
	if err != nil || proof(reload, updated) != 200 || proof(reload, original) != 403 {
		t.Fatal("rotated proof did not survive reload")
	}
}

func TestOwnerThrottleAndStandalone(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	o, err := New(dir, origin, nil)
	if err != nil {
		t.Fatal(err)
	}
	o.limiter = rate.NewLimiter(0, 1)
	form := url.Values{"bootstrap": {"bad"}, "password": {password}, "confirm": {password}}
	if w := request(o, "POST", "/owner/setup", origin, form, nil); w.Code != 403 {
		t.Fatal("bad bootstrap")
	}
	if w := request(o, "POST", "/owner/setup", origin, form, nil); w.Code != 429 {
		t.Fatal("no throttle")
	}
}
