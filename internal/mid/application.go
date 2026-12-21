package mid

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localaccount"
	"github.com/uichat-mira/cloudpiercer/internal/webui"
	"golang.org/x/time/rate"
)

const ManifestPath = "/.well-known/mira-application"
const ProofPath = "/mira/verify-registration"
const StartPath = "/auth/login"
const CallbackPath = "/auth/callback"
const flowCookie = "__Host-cloudpiercer-flow"
const flowTTL = 5 * time.Minute

var appTokenPattern = regexp.MustCompile(`^mas_v1\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}$`)

type flow struct {
	offline   bool
	delegated bool
	verifier  string
	expires   time.Time
	complete  func(http.ResponseWriter, *http.Request, Login)
}
type Application struct {
	local                     *localaccount.Store
	passwordLimit             *rate.Limiter
	appID, origin, authOrigin string
	revision                  int64
	managementUI              bool
	managementSession         func(*http.Request) string
	secret                    [32]byte
	registrationFile          string
	registrationMu            sync.Mutex
	ownerUI                   bool
	allowed                   func(string) bool
	http                      *http.Client
	mu                        sync.Mutex
	flows                     map[string]flow
	proofLimit, loginLimit    *rate.Limiter
}

func NewApplication(appID, origin, authOrigin, secret string, revision int64, allowed func(string) bool, transport ...http.RoundTripper) (*Application, error) {
	for _, s := range []string{origin, authOrigin} {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(s, " \\*") {
			return nil, errors.New("invalid HTTPS application or MID origin")
		}
	}
	// Require a locally generated 256-bit registration secret; MID accepts
	// this base64url shape. It is never used as an OAuth client secret.
	b, err := base64.RawURLEncoding.Strict().DecodeString(secret)
	if err != nil || len(b) != 32 || !appIDPattern.MatchString(appID) || revision < 1 || revision > 9007199254740991 || allowed == nil {
		return nil, errors.New("invalid application registration configuration")
	}
	var rt http.RoundTripper
	if len(transport) > 0 {
		rt = transport[0]
	}
	return &Application{appID: appID, origin: origin, authOrigin: authOrigin, revision: revision, secret: sha256.Sum256([]byte(secret)), allowed: allowed,
		http:  &http.Client{Transport: rt, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		flows: map[string]flow{}, proofLimit: rate.NewLimiter(1, 8), loginLimit: rate.NewLimiter(2, 16)}, nil
}
func (a *Application) clientID() string { return a.origin + "/oauth-client" }
func (a *Application) callback() string { return a.origin + CallbackPath }
func (a *Application) manifest() map[string]any {
	resource := a.origin + "/mcp"
	return map[string]any{"schemaVersion": "1", "appId": a.appID, "projectId": "cloudpiercer", "name": "穿云 Cloudpiercer", "homeUrl": a.origin + "/", "iconUrl": a.origin + webui.IconPath, "manifestRevision": a.revision,
		"oauth":                    map[string]any{"clientId": a.clientID(), "redirectUris": []string{a.callback()}},
		"registrationVerification": map[string]any{"endpoint": a.origin + ProofPath},
		"services":                 []any{map[string]any{"serviceId": ServiceID, "name": "穿云", "type": "mcp", "protocol": map[string]any{"name": "mcp", "version": "2026-07-28", "endpoint": resource}, "resource": resource, "scopes": []string{Scope}, "targets": []string{"desktop", "mobile"}}}}
}
func jsonReply(w http.ResponseWriter, v any, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func randomValue() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// EnableManagementUI is called once at startup when pairing is configured.
func (a *Application) EnableManagementUI(session func(*http.Request) string) {
	a.managementUI = true
	a.managementSession = session
}
func (a *Application) ManagementUIEnabled() bool { return a.managementUI }
func (a *Application) EnableOwnerUI()            { a.ownerUI = true }
func (a *Application) AuthOrigin() string        { return a.authOrigin }

func (a *Application) Register(mux *http.ServeMux) {
	webui.Register(mux, webui.Page{Hosted: true, Managed: a.managementUI, OwnerEnabled: a.ownerUI, AuthOrigin: a.authOrigin}, a.managementSession)
	if a.local != nil {
		mux.HandleFunc("/auth/local", a.localLogin)
		mux.HandleFunc("/auth/register", a.localLogin)
		mux.Handle(StartPath, a)
		mux.Handle("/", a)
		return
	}
	for _, path := range []string{ManifestPath, ProofPath, StartPath, CallbackPath, "/"} {
		mux.Handle(path, a)
	}
}
func (a *Application) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
	// Public landing links may carry campaign parameters; protocol routes retain strict query validation.
	if r.URL.Path != "/" && r.URL.Path != CallbackPath && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		http.NotFound(w, r)
		return
	}
	if a.local != nil && r.URL.Path != "/" && r.URL.Path != StartPath {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == ProofPath {
		if r.Method != "POST" {
			http.Error(w, "method not allowed", 405)
			return
		}
		if !a.proofLimit.Allow() {
			http.Error(w, "rate limited", 429)
			return
		}
		if r.Header.Get("Origin") != "" || strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]) != "application/json" {
			http.Error(w, "registration rejected", 403)
			return
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		fields, e := exact(b, "appId", "appSecret")
		var id, secret string
		if err != nil || e != nil || json.Unmarshal(fields["appId"], &id) != nil || json.Unmarshal(fields["appSecret"], &secret) != nil {
			http.Error(w, "registration rejected", 403)
			return
		}
		if id != a.appID || !a.registrationMatches(secret) {
			http.Error(w, "registration rejected", 403)
			return
		}
		jsonReply(w, map[string]any{"ok": true, "appId": a.appID}, 200)
		return
	}
	if r.Method != "GET" {
		http.Error(w, "method not allowed", 405)
		return
	}
	switch r.URL.Path {
	case ManifestPath:
		jsonReply(w, a.manifest(), 200)
	case "/":
		data := webui.Page{View: "home", Title: "穿云", Hosted: true, Managed: a.managementUI, OwnerEnabled: a.ownerUI, Endpoint: a.origin + "/mcp", AuthOrigin: a.authOrigin}
		if a.managementSession != nil {
			data.Account = a.managementSession(r)
			data.SignedIn = data.Account != ""
		}
		webui.Render(w, http.StatusOK, data)
	case StartPath:
		a.start(w, r)
	case CallbackPath:
		a.finish(w, r)
	default:
		http.NotFound(w, r)
	}
}
func (a *Application) start(w http.ResponseWriter, r *http.Request) {
	// The public product login must use the same verified browser session
	// as device management. Preserve the old URL, not the old dead-end flow.
	if a.managementUI {
		http.Redirect(w, r, "/pair/verify", http.StatusSeeOther)
		return
	}
	a.begin(w, r, nil)
}
func (a *Application) begin(w http.ResponseWriter, r *http.Request, complete func(http.ResponseWriter, *http.Request, Login)) {
	a.beginOAuth(w, r, false, false, complete)
}
func (a *Application) beginOAuth(w http.ResponseWriter, r *http.Request, offline, delegated bool, complete func(http.ResponseWriter, *http.Request, Login)) {
	if !a.loginLimit.Allow() {
		http.Error(w, "rate limited", 429)
		return
	}
	state, verifier := randomValue(), randomValue()
	now := time.Now()
	a.mu.Lock()
	for k, f := range a.flows {
		if !f.expires.After(now) {
			delete(a.flows, k)
		}
	}
	if len(a.flows) >= 256 {
		a.mu.Unlock()
		http.Error(w, "authorization capacity reached", 503)
		return
	}
	a.flows[state] = flow{offline: offline, delegated: delegated, verifier: verifier, expires: now.Add(flowTTL), complete: complete}
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: state, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(flowTTL.Seconds())})
	if a.local != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
		io.WriteString(w, `<!doctype html><meta charset="utf-8"><title>登录穿云</title><form method="post" action="/auth/local"><label>用户名<input name="username" autocomplete="username" required></label><label>密码<input type="password" name="password" autocomplete="current-password" required></label><button>登录</button></form>`)
		return
	}
	challenge := sha256.Sum256([]byte(verifier))
	query := url.Values{"response_type": {"code"}, "client_id": {a.clientID()}, "redirect_uri": {a.callback()}, "state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"}}
	if offline {
		query.Set("scope", "offline_access")
	}
	target := a.authOrigin + "/v1/oauth/authorize?" + query.Encode()
	if r.Method == http.MethodPost {
		// Break CSP's form submission redirect chain using a fresh document.
		webui.Render(w, http.StatusOK, webui.Page{View: "oauth-return", Title: "继续 Mira ID 授权", Hosted: true, OAuthReturnURL: target})
		return
	}
	http.Redirect(w, r, target, 303)
}

type appIdentity struct {
	Issuer    string    `json:"issuer"`
	Subject   string    `json:"subject"`
	Audience  string    `json:"audience"`
	AppID     string    `json:"appId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (a *Application) validIdentity(i appIdentity) bool {
	return i.Issuer == Issuer && identity(i.Subject) && i.Audience == a.clientID() && i.AppID == a.appID && i.ExpiresAt.After(time.Now()) && i.ExpiresAt.Before(time.Now().Add(3601*time.Second))
}
func (a *Application) finish(w http.ResponseWriter, r *http.Request) {
	fail := func() { http.Error(w, "Mira ID authorization failed", 403) }
	q, err := url.ParseQuery(r.URL.RawQuery)
	cookies := r.CookiesNamed(flowCookie)
	if err != nil || len(q["state"]) != 1 || len(q["code"]) != 1 || len(q) != 2 || len(cookies) != 1 || subtle.ConstantTimeCompare([]byte(cookies[0].Value), []byte(q.Get("state"))) != 1 || len(q.Get("code")) > 4096 || q.Get("code") == "" {
		fail()
		return
	}
	state := q.Get("state")
	a.mu.Lock()
	f, ok := a.flows[state]
	delete(a.flows, state)
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	if !ok || !f.expires.After(time.Now()) {
		fail()
		return
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {a.clientID()}, "redirect_uri": {a.callback()}, "code": {q.Get("code")}, "code_verifier": {f.verifier}}
	var token applicationToken
	if a.exchange(r.Context(), "POST", "/v1/oauth/token", form.Encode(), "", &token) != nil {
		fail()
		return
	}
	login, err := a.tokenLogin(token, f.offline)
	if err != nil || a.validateLogin(r.Context(), login) != nil {
		fail()
		return
	}
	if f.delegated {
		login.serviceRevision, err = a.serviceRevision(r.Context(), login)
		if err != nil {
			fail()
			return
		}
	}
	if f.complete != nil {
		f.complete(w, r, login)
		return
	}
	// No local management session in this slice. MID owns the service grant;
	// the temporary app login credential is discarded, never used as MCP auth.
	webui.Render(w, http.StatusOK, webui.Page{Title: "Mira ID 授权已完成", Message: "请从 Mira 终端的关联服务连接穿云。设备访问仍受本地授权限制。", Hosted: true, Back: "/"})
}
func (a *Application) exchange(ctx context.Context, method, path, body, bearer string, out any) error {
	r, err := http.NewRequestWithContext(ctx, method, a.authOrigin+path, strings.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Accept", "application/json")
	if method == "POST" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	// A standard transport that never obtained a connection cannot
	// have delivered the rotation request. Other network failures
	// remain ambiguous, even if the response was never received.
	var connected atomic.Bool
	_, standardTransport := a.http.Transport.(*http.Transport)
	canTrace := a.http.Transport == nil || standardTransport
	if canTrace {
		r = r.WithContext(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{
			GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
		}))
	}
	resp, err := a.http.Do(r)
	if err != nil {
		if canTrace && !connected.Load() {
			return errMIDNotSent
		}
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16385))
	if resp.StatusCode != 200 {
		var envelope struct{ Error struct{ Code string } }
		if err == nil && len(b) <= 16384 {
			_ = json.Unmarshal(b, &envelope)
		}
		return &midHTTPError{status: resp.StatusCode, code: envelope.Error.Code}
	}
	if err != nil || len(b) > 16384 {
		return errors.New("invalid MID response")
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("invalid MID response")
	}
	return nil
}

// Login is an application-scoped MID session, not a resource access token.
// Long-lived credentials exist only for explicitly authorized delegated clients.
type Login struct {
	LocalVersion                               string
	Subject                                    string
	ExpiresAt                                  time.Time
	token                                      string
	refresh                                    string
	refreshExpiresAt, refreshAbsoluteExpiresAt time.Time
	serviceRevision                            int64
}

// BeginManagementLogin shares the existing MID authorization-code/PKCE flow.
// The callback receives only a verified application session.
func (a *Application) BeginManagementLogin(w http.ResponseWriter, r *http.Request, complete func(http.ResponseWriter, *http.Request, Login)) {
	a.begin(w, r, complete)
}

func (a *Application) AllowsAccount(subject string) bool {
	return identity(subject) && a.allowed(subject)
}
