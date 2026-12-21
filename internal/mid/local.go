package mid

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localaccount"
	"github.com/uichat-mira/cloudpiercer/internal/webui"
	"golang.org/x/time/rate"
)

// Local mode shares the browser flow, consent and grant ledger, without
// registering MID endpoints or minting synthetic upstream credentials.
func NewLocalApplication(origin, dir string) (*Application, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host {
		return nil, errors.New("invalid local origin")
	}
	users, err := localaccount.Open(dir)
	if err != nil {
		return nil, err
	}
	return &Application{local: users, origin: origin, appID: "local:accounts", flows: map[string]flow{}, loginLimit: rate.NewLimiter(2, 16), passwordLimit: rate.NewLimiter(1, 8), allowed: func(id string) bool { _, v := users.Active(id); return v != "" }}, nil
}
func (a *Application) LocalAccounts() *localaccount.Store { return a.local }
func (a *Application) Current(id, version string) bool {
	if a.local == nil {
		return version == ""
	}
	_, v := a.local.Active(id)
	return v != "" && v == version
}
func (a *Application) loginPage(w http.ResponseWriter, status int, notice string) {
	webui.Render(w, status, webui.Page{View: "local-login", Title: "登录穿云", Local: true, Registration: a.local.RegistrationOpen(), OwnerEnabled: a.ownerUI, Message: notice})
}
func (a *Application) localLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
	if r.URL.RawQuery != "" || r.Method != "POST" || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != a.origin || strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]) != "application/x-www-form-urlencoded" {
		http.Error(w, "invalid login request", 403)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil || len(r.PostForm) != 2 || len(r.PostForm["username"]) != 1 || len(r.PostForm["password"]) != 1 {
		http.Error(w, "invalid form", 400)
		return
	}
	if !a.passwordLimit.Allow() {
		http.Error(w, "too many attempts", 429)
		return
	}
	username, password := r.PostForm.Get("username"), r.PostForm.Get("password")
	if r.URL.Path == "/auth/register" {
		if a.local.Create(username, password, false) != nil {
			a.loginPage(w, 403, "注册未完成，请检查用户名、密码及注册状态。")
			return
		}
		if _, err := r.Cookie(flowCookie); err != nil {
			http.Redirect(w, r, "/pair/verify", 303)
			return
		}
	}
	cookies := r.CookiesNamed(flowCookie)
	if len(cookies) != 1 {
		http.Error(w, "missing login flow", 403)
		return
	}
	state := cookies[0].Value
	a.mu.Lock()
	f, ok := a.flows[state]
	delete(a.flows, state)
	a.mu.Unlock()
	if !ok || f.complete == nil || !f.expires.After(time.Now()) {
		http.Error(w, "expired login flow", 403)
		return
	}
	user, version, err := a.local.Authenticate(username, password)
	if err != nil {
		a.mu.Lock()
		if len(a.flows) < 256 {
			a.flows[state] = f
		}
		a.mu.Unlock()
		a.loginPage(w, 403, "用户名或密码有误，或账号已停用。")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	ttl := time.Hour
	if f.delegated && f.offline {
		ttl = 365 * 24 * time.Hour
	}
	f.complete(w, r, Login{Subject: user.ID, LocalVersion: version, ExpiresAt: time.Now().Add(ttl)})
}
