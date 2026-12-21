package mid

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/webui"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/time/rate"
)

// The broker only delegates this instance's MCP resource; MID remains the
// identity authority. Delegated sessions remain process-local until grant
// persistence is enabled; durable client registration is independent.
const (
	ResourceMetadataPath = "/.well-known/oauth-protected-resource/mcp"
	serverMetadataPath   = "/.well-known/oauth-authorization-server"
	consentPath          = "/oauth/consent"
	consentCookiePrefix  = "__Host-cloudpiercer-consent-"
	accessPrefix         = "cp_at_"
	patPrefix            = "cp_pat_"
	refreshPrefix        = "cp_rt_"
	maxClients           = 200
	maxPending           = 256
	maxGrants            = 256
	registrationIdle     = 15 * time.Minute
)

var pkcePattern = regexp.MustCompile("^[A-Za-z0-9._~-]{43,128}$")
var challengePattern = regexp.MustCompile("^[A-Za-z0-9_-]{43}$")

type client struct {
	id, name, method, kind string
	redirects              []string
	secret                 [32]byte
	refresh                bool
	lastUsed               time.Time
}
type authorization struct {
	client                     *client
	redirect, state, challenge string
}
type consent struct {
	request     authorization
	login       Login
	expires     time.Time
	devices     []string
	pins        map[string][32]byte
	cookieNonce string
	formProof   [32]byte
}
type grant struct {
	id              string
	patName         string
	patDays         int
	lastUsed        time.Time
	pins            map[string][32]byte
	client          *client
	login           Login
	handler         http.Handler
	ctx             context.Context
	cancel          context.CancelFunc
	access, refresh [32]byte
	accessExpiry    time.Time
	refreshExpiry   time.Time
	refreshPending  bool
	upstreamMu      *sync.Mutex
	spent           [][32]byte
}
type codeRecord struct {
	request authorization
	grant   *grant
	expires time.Time
}

// DelegationPolicy returns an exact current resource list and creates a
// fresh, independently constrained consumer identity per approval, never
// impersonating a MID terminal. The handler must enforce live revocation.
type DelegationPolicy struct {
	AccountWide bool

	Devices  func(subject string) []string
	Handler  func(subject string, devices []string) http.Handler
	Snapshot func(subject string, devices []string) map[string][32]byte
	Restore  func(subject string, pins map[string][32]byte) http.Handler
}
type Broker struct {
	// DevicesForDisplay supplies labels only. Consent still uses the policy IDs.
	DevicesForDisplay func(string) []webui.Device

	app             *Application
	policy          DelegationPolicy
	mu              sync.Mutex
	clients         map[string]*client
	pending         map[string]consent
	codes           map[[32]byte]codeRecord
	access, refresh map[[32]byte]*grant
	spentRefresh    map[[32]byte]*grant
	grants          map[*grant]bool
	limit           *rate.Limiter
	clientPath      string
	grantStore      *grantStore
}

func NewBroker(a *Application, policy DelegationPolicy) (*Broker, error) {
	if a == nil || policy.Devices == nil || policy.Handler == nil {
		return nil, errors.New("delegation policy required")
	}
	return &Broker{app: a, policy: policy, clients: map[string]*client{}, pending: map[string]consent{}, codes: map[[32]byte]codeRecord{}, access: map[[32]byte]*grant{}, refresh: map[[32]byte]*grant{}, spentRefresh: map[[32]byte]*grant{}, grants: map[*grant]bool{}, limit: rate.NewLimiter(10, 40)}, nil
}
func (b *Broker) resource() string { return b.app.origin + "/mcp" }
func (b *Broker) Register(mux *http.ServeMux) {
	metadata := auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{Resource: b.resource(), AuthorizationServers: []string{b.app.origin}, ScopesSupported: []string{Scope}, BearerMethodsSupported: []string{"header"}, ResourceName: "Cloudpiercer"})
	mux.Handle(ResourceMetadataPath, metadata)
	mux.Handle("/.well-known/oauth-protected-resource", metadata)
	for _, p := range []string{serverMetadataPath, "/register", "/authorize", consentPath, "/token", "/revoke"} {
		mux.Handle(p, b)
	}
}
func (b *Broker) Challenge() string {
	return `Bearer resource_metadata="` + b.app.origin + ResourceMetadataPath + `", scope="` + Scope + `"`
}
func (b *Broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	if r.URL.Path == serverMetadataPath && r.Method == "GET" {
		jsonReply(w, map[string]any{"issuer": b.app.origin, "authorization_endpoint": b.app.origin + "/authorize", "token_endpoint": b.app.origin + "/token", "registration_endpoint": b.app.origin + "/register", "revocation_endpoint": b.app.origin + "/revoke", "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"}, "revocation_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"}, "scopes_supported": []string{Scope}, "authorization_response_iss_parameter_supported": true}, 200)
		return
	}
	if !b.limit.Allow() {
		oauthError(w, "temporarily_unavailable", 429)
		return
	}
	switch {
	case r.URL.Path == "/register" && r.Method == "POST":
		b.register(w, r)
	case r.URL.Path == "/authorize" && r.Method == "GET":
		b.authorize(w, r)
	case r.URL.Path == consentPath && r.Method == "GET":
		b.showConsent(w, r)
	case r.URL.Path == consentPath && r.Method == "POST":
		b.approve(w, r)
	case r.URL.Path == "/token" && r.Method == "POST":
		b.token(w, r)
	case r.URL.Path == "/revoke" && r.Method == "POST":
		b.revoke(w, r)
	default:
		http.Error(w, "method not allowed", 405)
	}
}
func oauthError(w http.ResponseWriter, kind string, status int) {
	jsonReply(w, map[string]string{"error": kind}, status)
}
func validRedirect(raw, kind string) bool {
	if len(raw) > 2048 || strings.ContainsAny(raw, " \\\r\n\t") {
		return false
	}
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || strings.Contains(raw, "#") {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	return kind == "native" && u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "[::1]" || u.Hostname() == "::1" || u.Hostname() == "localhost")
}
func (b *Broker) register(w http.ResponseWriter, r *http.Request) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		oauthError(w, "invalid_client_metadata", 400)
		return
	}
	var input struct {
		Redirects []string `json:"redirect_uris"`
		Name      string   `json:"client_name"`
		Method    string   `json:"token_endpoint_auth_method"`
		Kind      string   `json:"application_type"`
		Grants    []string `json:"grant_types"`
		Response  []string `json:"response_types"`
		Scope     string   `json:"scope"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF {
		oauthError(w, "invalid_client_metadata", 400)
		return
	}
	if input.Kind == "" {
		input.Kind = "web"
	}
	if input.Method == "" {
		input.Method = "client_secret_basic"
	}
	if len(input.Redirects) < 1 || len(input.Redirects) > 10 || len(input.Name) > 160 || !slices.Contains([]string{"web", "native"}, input.Kind) || !slices.Contains([]string{"none", "client_secret_basic", "client_secret_post"}, input.Method) || input.Kind == "native" && input.Method != "none" || input.Scope != "" && input.Scope != Scope || len(input.Response) > 0 && !slices.Equal(input.Response, []string{"code"}) {
		oauthError(w, "invalid_client_metadata", 400)
		return
	}
	for _, u := range input.Redirects {
		if !validRedirect(u, input.Kind) {
			oauthError(w, "invalid_redirect_uri", 400)
			return
		}
	}
	for _, g := range input.Grants {
		if g != "authorization_code" && g != "refresh_token" {
			oauthError(w, "invalid_client_metadata", 400)
			return
		}
	}
	if len(input.Grants) > 0 && !slices.Contains(input.Grants, "authorization_code") {
		oauthError(w, "invalid_client_metadata", 400)
		return
	}
	c := &client{id: "cp_cl_" + randomValue(), name: input.Name, method: input.Method, kind: input.Kind, redirects: input.Redirects, refresh: slices.Contains(input.Grants, "refresh_token"), lastUsed: time.Now()}
	secret := ""
	if c.method != "none" {
		secret = randomValue()
		c.secret = sha256.Sum256([]byte(secret))
	}
	b.mu.Lock()
	b.cleanup()
	limit := maxClients
	if b.clientPath != "" {
		limit = durableClientLimit
	}
	if len(b.clients) >= limit {
		b.mu.Unlock()
		oauthError(w, "temporarily_unavailable", 503)
		return
	}
	b.clients[c.id] = c
	if err := b.saveClients(); err != nil {
		delete(b.clients, c.id)
		b.mu.Unlock()
		slog.Error("OAuth client registration persistence failed")
		oauthError(w, "temporarily_unavailable", 503)
		return
	}
	b.mu.Unlock()
	grants := []string{"authorization_code"}
	if c.refresh {
		grants = append(grants, "refresh_token")
	}
	out := map[string]any{"client_id": c.id, "client_id_issued_at": time.Now().Unix(), "client_name": c.name, "redirect_uris": c.redirects, "application_type": c.kind, "token_endpoint_auth_method": c.method, "grant_types": grants, "response_types": []string{"code"}, "scope": Scope}
	if secret != "" {
		out["client_secret"] = secret
		out["client_secret_expires_at"] = 0
	}
	slog.Info("OAuth client registered", "refresh_enabled", c.refresh, "auth_method", c.method)
	jsonReply(w, out, 201)
}
func single(v url.Values) bool {
	for _, x := range v {
		if len(x) != 1 {
			return false
		}
	}
	return true
}
func (b *Broker) resourceMatches(v url.Values) bool {
	return !v.Has("resource") || v.Get("resource") == b.resource()
}
func (b *Broker) authorize(w http.ResponseWriter, r *http.Request) {
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil || !single(q) || len(r.URL.RawQuery) > 8192 {
		oauthError(w, "invalid_request", 400)
		return
	}
	b.mu.Lock()
	b.cleanup()
	c := b.clients[q.Get("client_id")]
	if c != nil {
		c.lastUsed = time.Now()
	}
	b.mu.Unlock()
	redirect := q.Get("redirect_uri")
	if c == nil || !slices.Contains(c.redirects, redirect) {
		oauthError(w, "invalid_request", 400)
		return
	}
	ch := q.Get("code_challenge")
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || !challengePattern.MatchString(ch) || q.Get("state") == "" || len(q.Get("state")) > 1024 || !b.resourceMatches(q) || (q.Get("scope") != "" && q.Get("scope") != Scope) {
		oauthError(w, "invalid_request", 400)
		return
	}
	req := authorization{client: c, redirect: redirect, state: q.Get("state"), challenge: ch}
	b.app.beginOAuth(w, r, c.refresh, true, func(w http.ResponseWriter, r *http.Request, l Login) {
		devices := b.policy.Devices(l.Subject)
		if len(devices) == 0 {
			b.redirect(w, r, req, "error", "access_denied")
			return
		}
		var pins map[string][32]byte
		if b.grantStore != nil {
			pins = b.policy.Snapshot(l.Subject, devices)
			if len(pins) != len(devices) {
				b.redirect(w, r, req, "error", "access_denied")
				return
			}
		}
		nonce, viewID := randomValue(), randomValue()
		b.mu.Lock()
		b.cleanup()
		if len(b.pending) >= maxPending {
			b.mu.Unlock()
			oauthError(w, "temporarily_unavailable", 503)
			return
		}
		if b.clients[c.id] != c {
			b.mu.Unlock()
			oauthError(w, "invalid_client", 400)
			return
		}
		c.lastUsed = time.Now()
		b.pending[viewID] = consent{request: req, login: l, expires: time.Now().Add(flowTTL), devices: append([]string(nil), devices...), pins: pins, cookieNonce: nonce}
		b.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: consentCookiePrefix + viewID, Value: nonce, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(flowTTL.Seconds())})
		// The MID callback URL contains a spent authorization code. Render
		// only after a fresh same-origin navigation to the consent endpoint.
		http.Redirect(w, r, consentPath+"?flow="+viewID, http.StatusSeeOther)
	})
}

// Error reasons are safe for diagnostics: never log cookies, codes, form
// bodies, redirects or credentials.
func consentError(w http.ResponseWriter, reason string) {
	slog.Warn("OAuth consent rejected", "reason", reason)
	webui.Render(w, http.StatusForbidden, webui.Page{Title: "授权未完成", Message: "授权请求无效或已过期，请返回原客户端重新发起连接。错误：" + reason, Back: "/", Hosted: true})
}

func consentCookieError(w http.ResponseWriter, r *http.Request, count int) {
	reason := "consent_session_missing"
	if count > 1 {
		reason = "consent_session_duplicate"
	}
	// Log only the request method and number of matching cookies, not their values.
	slog.Warn("OAuth consent cookie count", "method", r.Method, "count", count)
	consentError(w, reason)
}

func (b *Broker) showConsent(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 1 || len(q["flow"]) != 1 || !challengePattern.MatchString(q.Get("flow")) {
		consentError(w, "consent_flow_invalid")
		return
	}
	cookies := r.CookiesNamed(consentCookiePrefix + q.Get("flow"))
	if len(cookies) != 1 {
		consentCookieError(w, r, len(cookies))
		return
	}
	flowID := q.Get("flow")
	b.mu.Lock()
	b.cleanup()
	p, ok := b.pending[flowID]
	if !ok {
		b.mu.Unlock()
		consentError(w, "consent_expired")
		return
	}
	if subtle.ConstantTimeCompare([]byte(p.cookieNonce), []byte(cookies[0].Value)) != 1 {
		b.mu.Unlock()
		consentError(w, "consent_session_mismatch")
		return
	}
	// The cookie is a prerequisite for opening the consent page. The
	// same-origin form receives a different, single-use secret which is
	// never placed in a URL or cookie. Reload invalidates the old form.
	proof := randomValue()
	p.formProof = sha256.Sum256([]byte(proof))
	b.pending[flowID] = p
	b.mu.Unlock()
	var labels []webui.Device
	if b.DevicesForDisplay != nil {
		labels = b.DevicesForDisplay(p.login.Subject)
	}
	webui.Render(w, http.StatusOK, webui.Page{
		AccountWide: b.policy.AccountWide,
		Devices:     labels,
		View:        "oauth-consent", Title: "连接授权", Local: b.app.local != nil, Hosted: b.app.local == nil,
		ConsentProof: proof, ConsentFlow: flowID, ConsentClient: p.request.client.name, ConsentRedirect: p.request.redirect,
		ConsentSubject: p.login.Subject, ConsentDevices: p.devices,
	})
}

func form(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	return formWithRepeated(w, r, "")
}
func formWithRepeated(w http.ResponseWriter, r *http.Request, repeated string) (url.Values, bool) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		return nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if r.ParseForm() != nil {
		return nil, false
	}
	for key, values := range r.PostForm {
		if key != repeated && len(values) != 1 {
			return nil, false
		}
		if key == repeated && len(values) > 256 {
			return nil, false
		}
	}
	return r.PostForm, true
}
func (b *Broker) redirect(w http.ResponseWriter, r *http.Request, a authorization, key, val string) {
	u, _ := url.Parse(a.redirect)
	q := u.Query()
	q.Del("code")
	q.Del("error")
	q.Set(key, val)
	q.Set("state", a.state)
	q.Set("iss", b.app.origin)
	u.RawQuery = q.Encode()
	if r.Method == http.MethodPost && r.URL.Path == consentPath {
		// A fresh navigation document breaks the form-action redirect chain.
		// The URL is derived only from the validated registered redirect.
		webui.Render(w, http.StatusOK, webui.Page{View: "oauth-return", Title: "返回客户端", Hosted: true, OAuthReturnURL: u.String()})
		return
	}
	http.Redirect(w, r, u.String(), 303)
}
func (b *Broker) approve(w http.ResponseWriter, r *http.Request) {
	f, ok := formWithRepeated(w, r, "device")
	allow := f.Get("decision") == "allow"
	validScope := len(f["device"]) > 0
	if b.policy.AccountWide {
		validScope = f.Get("scope") == "account"
	}
	if !ok || (allow && (len(f) != 4 || !validScope)) ||
		(!allow && (len(f) != 3 || f.Get("decision") != "deny")) ||
		!challengePattern.MatchString(f.Get("flow")) || !challengePattern.MatchString(f.Get("proof")) {
		consentError(w, "consent_form_invalid")
		return
	}
	// A form issued by an authenticated consent GET may survive a browser
	// dropping cookies on POST. Never accept an absent/mismatched Origin,
	// an unrendered flow, or a conflicting cookie in its place.
	origins := r.Header.Values("Origin")
	if len(origins) != 1 || origins[0] != b.app.origin {
		consentError(w, "consent_origin_invalid")
		return
	}
	flowID := f.Get("flow")
	cookies := r.CookiesNamed(consentCookiePrefix + flowID)
	if len(cookies) > 1 {
		consentCookieError(w, r, len(cookies))
		return
	}
	proof := sha256.Sum256([]byte(f.Get("proof")))
	b.mu.Lock()
	b.cleanup()
	p, ok := b.pending[flowID]
	if !ok {
		b.mu.Unlock()
		consentError(w, "consent_expired")
		return
	}
	if len(cookies) == 1 && subtle.ConstantTimeCompare([]byte(cookies[0].Value), []byte(p.cookieNonce)) != 1 {
		b.mu.Unlock()
		consentError(w, "consent_session_mismatch")
		return
	}
	if p.formProof == ([32]byte{}) || subtle.ConstantTimeCompare(proof[:], p.formProof[:]) != 1 {
		b.mu.Unlock()
		consentError(w, "consent_proof_invalid")
		return
	}
	delete(b.pending, flowID)
	b.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: consentCookiePrefix + flowID, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	if f.Get("decision") == "deny" {
		b.redirect(w, r, p.request, "error", "access_denied")
		return
	}
	available := b.policy.Devices(p.login.Subject)
	devices := append([]string(nil), f["device"]...)
	if b.policy.AccountWide {
		devices = p.devices
	}
	slices.Sort(devices)
	if len(devices) == 0 || len(slices.Compact(append([]string(nil), devices...))) != len(devices) ||
		!slices.Equal(available, p.devices) {
		b.redirect(w, r, p.request, "error", "access_denied")
		return
	}
	for _, id := range devices {
		if !slices.Contains(p.devices, id) {
			b.redirect(w, r, p.request, "error", "access_denied")
			return
		}
	}
	if err := b.app.validateDelegatedLogin(r.Context(), p.login); err != nil {
		if errors.Is(err, errGrantInvalid) {
			b.redirect(w, r, p.request, "error", "access_denied")
		} else {
			b.redirect(w, r, p.request, "error", "temporarily_unavailable")
		}
		return
	}
	var pins map[string][32]byte
	var h http.Handler
	if b.grantStore != nil {
		pins = b.policy.Snapshot(p.login.Subject, devices)
		expected := make(map[string][32]byte, len(devices))
		for _, id := range devices {
			expected[id] = p.pins[id]
		}
		if len(pins) != len(devices) || !maps.Equal(expected, pins) {
			b.redirect(w, r, p.request, "error", "access_denied")
			return
		}
		h = b.policy.Restore(p.login.Subject, pins)
	} else {
		h = b.policy.Handler(p.login.Subject, devices)
	}
	if h == nil {
		b.redirect(w, r, p.request, "error", "access_denied")
		return
	}
	b.mu.Lock()
	b.cleanup()
	if b.clients[p.request.client.id] != p.request.client {
		b.mu.Unlock()
		oauthError(w, "invalid_client", 400)
		return
	}
	p.request.client.lastUsed = time.Now()
	if len(b.grants) >= maxGrants {
		b.mu.Unlock()
		oauthError(w, "temporarily_unavailable", 503)
		return
	}
	ctx, cancel := context.WithDeadline(context.Background(), p.login.absoluteDeadline())
	g := &grant{id: randomValue(), pins: pins, client: p.request.client, login: p.login, handler: h, ctx: ctx, cancel: cancel}
	b.grants[g] = true
	code := randomValue()
	b.codes[sha256.Sum256([]byte(code))] = codeRecord{request: p.request, grant: g, expires: time.Now().Add(flowTTL)}
	b.mu.Unlock()
	slog.Info("OAuth consent callback issued", "result", "authorization_code")
	b.redirect(w, r, p.request, "code", code)
}
func (b *Broker) authenticate(r *http.Request, f url.Values) *client {
	if len(r.Header.Values("Authorization")) > 1 {
		return nil
	}
	id, secret, basic := r.BasicAuth()
	if basic {
		if f.Has("client_id") || f.Has("client_secret") {
			return nil
		}
		var err error
		id, err = url.QueryUnescape(id)
		if err != nil {
			return nil
		}
		secret, err = url.QueryUnescape(secret)
		if err != nil {
			return nil
		}
	} else {
		if r.Header.Get("Authorization") != "" {
			return nil
		}
		id, secret = f.Get("client_id"), f.Get("client_secret")
	}
	b.mu.Lock()
	b.cleanup()
	c := b.clients[id]
	b.mu.Unlock()
	if c == nil {
		return nil
	}
	switch c.method {
	case "none":
		if basic || f.Has("client_secret") {
			return nil
		}
	case "client_secret_post":
		if basic || !f.Has("client_secret") {
			return nil
		}
	case "client_secret_basic":
		if !basic {
			return nil
		}
	}
	if c.method != "none" {
		h := sha256.Sum256([]byte(secret))
		if subtle.ConstantTimeCompare(h[:], c.secret[:]) != 1 {
			return nil
		}
	}
	return c
}
func (b *Broker) drop(g *grant) {
	delete(b.access, g.access)
	delete(b.refresh, g.refresh)
	delete(b.grants, g)
	for key, c := range b.codes {
		if c.grant == g {
			delete(b.codes, key)
		}
	}
	for _, key := range g.spent {
		delete(b.spentRefresh, key)
	}
	g.cancel()
}
func (b *Broker) cleanup() {
	now := time.Now()
	for k, p := range b.pending {
		if !p.expires.After(now) || !p.login.ExpiresAt.After(now) {
			delete(b.pending, k)
		}
	}
	for k, c := range b.codes {
		if !c.expires.After(now) || c.grant.ctx.Err() != nil {
			delete(b.codes, k)
			b.drop(c.grant)
		}
	}
	for g := range b.grants {
		if !b.app.Current(g.login.Subject, g.login.LocalVersion) || g.ctx.Err() != nil || !g.live(now) || (g.client != nil && !g.client.refresh && g.access != ([32]byte{}) && !g.accessExpiry.After(now)) {
			b.drop(g)
		}
	}
	// Durable DCR registrations must survive user inactivity and restarts.
	// The bounded in-memory fixture retains its original idle cleanup.
	if b.clientPath != "" {
		return
	}
	busy := map[*client]bool{}
	for _, p := range b.pending {
		busy[p.request.client] = true
	}
	for g := range b.grants {
		busy[g.client] = true
	}
	for id, c := range b.clients {
		if !busy[c] && now.Sub(c.lastUsed) > registrationIdle {
			delete(b.clients, id)
		}
	}

}

// Mint commits the replacement before publishing any token or changing indexes.
func (b *Broker) mint(g *grant) (map[string]any, error) {
	next := *g
	next.spent = append([][32]byte(nil), g.spent...)
	if g.refresh != ([32]byte{}) {
		next.spent = append(next.spent, g.refresh)
	}
	if g.client.refresh && b.app.local != nil {
		next.refreshExpiry = minTime(time.Now().Add(90*24*time.Hour), g.login.ExpiresAt)
	} else if g.client.refresh && g.login.refresh != "" {
		next.refreshExpiry = minTime(time.Now().Add(90*24*time.Hour), g.login.refreshExpiresAt)
	}
	ttl := min(300, int(time.Until(next.deadline()).Seconds()))
	if ttl < 1 {
		return nil, errGrantInvalid
	}
	access := accessPrefix + randomValue()
	next.access = sha256.Sum256([]byte(access))
	next.accessExpiry = time.Now().Add(time.Duration(ttl) * time.Second)
	if next.accessExpiry.After(next.deadline()) {
		next.accessExpiry = next.deadline()
	}
	result := map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": ttl, "scope": Scope}
	if g.client.refresh {
		refresh := refreshPrefix + randomValue()
		next.refresh = sha256.Sum256([]byte(refresh))
		result["refresh_token"] = refresh
	}
	if err := b.saveGrantChange(g, &next); err != nil {
		return nil, err
	}
	delete(b.access, g.access)
	if g.refresh != ([32]byte{}) {
		delete(b.refresh, g.refresh)
		b.spentRefresh[g.refresh] = g
	}
	g.access, g.refresh, g.accessExpiry, g.spent, g.refreshExpiry = next.access, next.refresh, next.accessExpiry, next.spent, next.refreshExpiry
	g.client.lastUsed = time.Now()
	b.access[g.access] = g
	if g.refresh != ([32]byte{}) {
		b.refresh[g.refresh] = g
	}
	return result, nil
}

func (b *Broker) removeGrant(g *grant) error {
	if err := b.saveGrantChange(g, nil); err != nil {
		return err
	}
	b.drop(g)
	return nil
}

func (b *Broker) token(w http.ResponseWriter, r *http.Request) {
	// Record outcome without request parameters, tokens, codes or callback URLs.
	outcome, grantType := "invalid_request", "unknown"
	defer func() { slog.Info("OAuth token exchange", "grant_type", grantType, "outcome", outcome) }()
	f, ok := form(w, r)
	if !ok || !b.resourceMatches(f) || (f.Get("scope") != "" && f.Get("scope") != Scope) {
		oauthError(w, "invalid_request", 400)
		return
	}
	c := b.authenticate(r, f)
	if c == nil {
		w.Header().Set("WWW-Authenticate", `Basic realm="Cloudpiercer"`)
		outcome = "invalid_client"
		oauthError(w, "invalid_client", 401)
		return
	}
	var g *grant
	var key [32]byte
	mode := f.Get("grant_type")
	if mode == "authorization_code" || mode == "refresh_token" {
		grantType = mode
	}
	b.mu.Lock()
	b.cleanup()
	switch mode {
	case "authorization_code":
		key = sha256.Sum256([]byte(f.Get("code")))
		record, ok := b.codes[key]
		v := f.Get("code_verifier")
		hash := sha256.Sum256([]byte(v))
		if ok && record.request.client == c && record.request.redirect == f.Get("redirect_uri") && pkcePattern.MatchString(v) && subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(hash[:])), []byte(record.request.challenge)) == 1 {
			g = record.grant
		}
	case "refresh_token":
		key = sha256.Sum256([]byte(f.Get("refresh_token")))
		if c.refresh {
			if previous := b.spentRefresh[key]; previous != nil && previous.client == c {
				err := b.removeGrant(previous)
				b.mu.Unlock()
				if err != nil {
					outcome = "temporarily_unavailable"
					oauthError(w, "temporarily_unavailable", 503)
					return
				}
				outcome = "invalid_grant"
				oauthError(w, "invalid_grant", 400)
				return
			}
			g = b.refresh[key]
			if g != nil && g.client != c {
				g = nil
			}
		}
	default:
		b.mu.Unlock()
		outcome = "unsupported_grant_type"
		oauthError(w, "unsupported_grant_type", 400)
		return
	}
	b.mu.Unlock()
	if err := b.ensureGrant(r.Context(), g); err != nil {
		if errors.Is(err, errGrantInvalid) {
			outcome = "invalid_grant"
			oauthError(w, outcome, 400)
		} else {
			outcome = "temporarily_unavailable"
			oauthError(w, outcome, 503)
		}
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.grants[g] || g.ctx.Err() != nil || time.Until(g.deadline()) < time.Second {
		outcome = "invalid_grant"
		oauthError(w, "invalid_grant", 400)
		return
	}
	if mode == "authorization_code" {
		record, ok := b.codes[key]
		if !ok || record.grant != g || !record.expires.After(time.Now()) {
			outcome = "invalid_grant"
			oauthError(w, "invalid_grant", 400)
			return
		}
	} else {
		if b.refresh[key] != g {
			if b.spentRefresh[key] == g {
				if err := b.removeGrant(g); err != nil {
					outcome = "temporarily_unavailable"
					oauthError(w, "temporarily_unavailable", 503)
					return
				}
			}
			outcome = "invalid_grant"
			oauthError(w, "invalid_grant", 400)
			return
		}

	}
	result, err := b.mint(g)
	if err != nil {
		outcome = "temporarily_unavailable"
		oauthError(w, "temporarily_unavailable", 503)
		return
	}
	if mode == "authorization_code" {
		delete(b.codes, key)
	}
	outcome = "success"
	slog.Info("OAuth credential issued", "access_expires_in", result["expires_in"], "refresh_enabled", g.client.refresh, "authorization_expires_at", g.deadline())
	jsonReply(w, result, 200)
}
func (b *Broker) revoke(w http.ResponseWriter, r *http.Request) {
	f, ok := form(w, r)
	if !ok {
		oauthError(w, "invalid_request", 400)
		return
	}
	c := b.authenticate(r, f)
	if c == nil {
		oauthError(w, "invalid_client", 401)
		return
	}
	h := sha256.Sum256([]byte(f.Get("token")))
	b.mu.Lock()
	b.cleanup()
	g := b.access[h]
	if g == nil {
		g = b.refresh[h]
	}
	if g != nil && g.client == c {
		if err := b.removeGrant(g); err != nil {
			b.mu.Unlock()
			oauthError(w, "temporarily_unavailable", 503)
			return
		}
	}
	b.mu.Unlock()
	w.WriteHeader(200)
}

// Protect chooses the delegated path only for this broker's opaque token
// namespace. A failed token cannot fall back to MID or standalone access.
func (b *Broker) Protect(firstParty http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		values := r.Header.Values("Authorization")
		if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") {
			w.Header().Set("WWW-Authenticate", b.Challenge())
			http.Error(w, "unauthorized", 401)
			return
		}
		token := strings.TrimPrefix(values[0], "Bearer ")
		if !strings.HasPrefix(token, accessPrefix) && !strings.HasPrefix(token, patPrefix) {
			if b.app.local != nil || strings.HasPrefix(token, refreshPrefix) {
				w.Header().Set("WWW-Authenticate", b.Challenge())
				http.Error(w, "unauthorized", 401)
				return
			}
			w.Header().Set("WWW-Authenticate", b.Challenge())
			firstParty.ServeHTTP(w, r)
			return
		}
		h := sha256.Sum256([]byte(token))
		b.mu.Lock()
		g := b.access[h]
		if g != nil && !b.app.Current(g.login.Subject, g.login.LocalVersion) {
			g = nil
		}
		if g != nil && (g.patName != "") != strings.HasPrefix(token, patPrefix) {
			g = nil
		}
		var expiry time.Time
		if g != nil {
			if g.patName != "" {
				expiry = g.accessExpiry
			} else {
				expiry = minTime(g.accessExpiry, g.deadline())
			}
		}
		b.mu.Unlock()
		fail := func() {
			w.Header().Set("WWW-Authenticate", b.Challenge()+`, error="invalid_token"`)
			http.Error(w, "unauthorized", 401)
		}
		notExpired := func() bool { return expiry.IsZero() || expiry.After(time.Now()) }
		if g == nil || !notExpired() || g.ctx.Err() != nil {
			fail()
			return
		}
		// PAT is a local bearer credential. Only delegated OAuth needs MID.
		if g.patName == "" {
			if err := b.ensureGrant(r.Context(), g); err != nil {
				if errors.Is(err, errGrantInvalid) {
					fail()
				} else {
					w.Header().Set("Retry-After", "5")
					http.Error(w, "authorization service temporarily unavailable", http.StatusServiceUnavailable)
				}
				return
			}
		}
		b.mu.Lock()
		valid := b.access[h] == g && g.ctx.Err() == nil && g.live(time.Now())
		if valid && notExpired() {
			b.touchGrant(g)
		}
		b.mu.Unlock()
		if !valid || !notExpired() {
			fail()
			return
		}
		ctx, cancel := patContext(r.Context(), expiry)
		defer cancel()
		stop := context.AfterFunc(g.ctx, cancel)
		defer stop()
		req := r.Clone(ctx)
		req.Header.Del("Authorization")
		g.handler.ServeHTTP(w, req)
	})
}
