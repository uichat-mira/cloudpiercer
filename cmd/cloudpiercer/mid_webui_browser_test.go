package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/owner"
	"github.com/uichat-mira/cloudpiercer/internal/pairing"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
	"golang.org/x/time/rate"
)

// Browser integration exercises real application PKCE, session readback,
// durable binding reads and the embedded UI; only the upstream MID and
// transport readiness are fixtures. No production identity is used.
func TestMIDWebUIBrowser(t *testing.T) {
	if os.Getenv("CLOUDPIERCER_PLAYWRIGHT_MODULE") == "" || os.Getenv("CLOUDPIERCER_CHROME") == "" {
		t.Skip("browser opt-in; see docs/web-ui.md")
	}
	mux := http.NewServeMux()
	public := httptest.NewUnstartedServer(http.NewCrossOriginProtection().Handler(mux))
	defer public.Close()
	origin := "https://" + public.Listener.Addr().String()
	const appID = "app-browser-fixture"
	accounts := []string{"browser-owner", "browser-empty"}
	tokens := map[string]string{
		accounts[0]: "mas_v1." + strings.Repeat("a", 22) + "." + strings.Repeat("b", 43),
		accounts[1]: "mas_v1." + strings.Repeat("c", 22) + "." + strings.Repeat("d", 43),
	}
	expiry := time.Now().Add(20 * time.Minute).UTC().Truncate(time.Second)
	type authCode struct {
		subject, challenge string
		offline            bool
	}
	longTokens := map[string]string{}
	var mu sync.Mutex
	codes := map[string]authCode{}
	revoked := map[string]bool{}
	upstreamDown := false
	identity := func(subject string) map[string]any {
		return map[string]any{"issuer": mid.Issuer, "subject": subject, "audience": origin + "/oauth-client", "appId": appID, "expiresAt": expiry}
	}
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if upstreamDown && strings.HasPrefix(r.URL.Path, "/v1/") {
			http.Error(w, "fixture unavailable", 503)
			return
		}
		switch r.URL.Path {
		case "/fixture/down", "/fixture/up":
			if r.Method != "POST" {
				http.Error(w, "method", 405)
				return
			}
			upstreamDown = r.URL.Path == "/fixture/down"
			w.WriteHeader(204)
		case "/v1/oauth/authorize":
			q := r.URL.Query()
			if q.Get("redirect_uri") != origin+mid.CallbackPath || q.Get("code_challenge_method") != "S256" {
				http.Error(w, "fixture invalid request", 400)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			for _, subject := range accounts {
				code := q.Get("state") + "-" + subject
				codes[code] = authCode{subject, q.Get("code_challenge"), q.Get("scope") == "offline_access"}
				target := origin + mid.CallbackPath + "?" + url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
				fmt.Fprintf(w, "<p><a href=\"%s\">%s</a></p>", html.EscapeString(target), subject)
			}
		case "/v1/oauth/token":
			if r.ParseForm() != nil {
				http.Error(w, "fixture form", 400)
				return
			}
			code := r.PostForm.Get("code")
			entry, ok := codes[code]
			delete(codes, code)
			h := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if !ok || base64.RawURLEncoding.EncodeToString(h[:]) != entry.challenge {
				http.Error(w, "fixture PKCE", 400)
				return
			}
			out := identity(entry.subject)
			out["access_token"] = tokens[entry.subject]
			out["token_type"] = "Bearer"
			out["expires_in"] = 1200
			if entry.offline {
				digest := sha256.Sum256([]byte(code))
				encoded := base64.RawURLEncoding.EncodeToString(digest[:])
				token := "mas_v1." + encoded[:22] + "." + encoded
				longTokens[token] = entry.subject
				out["access_token"] = token
				out["scope"] = "offline_access"
				out["refresh_token"] = "mar_v1." + encoded[:22] + "." + encoded
				out["refreshExpiresAt"] = time.Now().Add(90 * 24 * time.Hour).UTC().Truncate(time.Second)
				out["refreshAbsoluteExpiresAt"] = time.Now().Add(365 * 24 * time.Hour).UTC().Truncate(time.Second)
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/v1/oauth/application-session/profile":
			for subject, token := range tokens {
				if !revoked[subject] && r.Header.Get("Authorization") == "Bearer "+token {
					_ = json.NewEncoder(w).Encode(map[string]string{"subject": subject, "preferred_username": "display-" + subject})
					return
				}
			}
			http.Error(w, "fixture revoked", 401)
		case "/v1/oauth/application-session/services":
			token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			subject := longTokens[token]
			for account, access := range tokens {
				if token == access {
					subject = account
				}
			}
			if subject == "" || revoked[subject] {
				w.WriteHeader(401)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "OAUTH_REAUTH_REQUIRED"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"services": []any{map[string]any{"appId": appID, "serviceId": mid.ServiceID, "resource": origin + "/mcp", "scopes": []string{mid.Scope}, "revision": 1, "manifestRevision": 1}}})
		case "/v1/oauth/application-session":
			if subject, ok := longTokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]; ok && !revoked[subject] {
				_ = json.NewEncoder(w).Encode(identity(subject))
				return
			}
			for subject, token := range tokens {
				if !revoked[subject] && r.Header.Get("Authorization") == "Bearer "+token {
					_ = json.NewEncoder(w).Encode(identity(subject))
					return
				}
			}
			http.Error(w, "fixture revoked", 401)
		case "/fixture/revoke-empty":
			// Test-only upstream action to simulate MID invalidation.
			if r.Method != "POST" {
				http.Error(w, "method", 405)
				return
			}
			revoked[accounts[1]] = true
			w.WriteHeader(204)
		default:
			http.NotFound(w, r)
		}
	}))
	defer issuer.Close()
	rt := issuer.Client().Transport.(*http.Transport).Clone()
	rt.TLSClientConfig.ServerName = "example.com"
	authOrigin := strings.Replace(issuer.URL, "127.0.0.1", "localhost", 1)
	app, err := mid.NewApplication(appID, origin, authOrigin, base64.RawURLEncoding.EncodeToString(make([]byte, 32)), 1, func(s string) bool { return s == accounts[0] || s == accounts[1] }, rt)
	if err != nil {
		t.Fatal(err)
	}
	v, err := mid.NewVerifier(appID, origin+"/mcp", []byte("{\"keys\":[{\"kty\":\"OKP\",\"crv\":\"Ed25519\",\"use\":\"sig\",\"alg\":\"EdDSA\",\"kid\":\"fixture\",\"x\":\"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\"}]}"))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := gateway.NewOwnedMIDRegistry(v)
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(t.TempDir(), "bindings.json")
	pin := fmt.Sprintf("%x", sha256.Sum256([]byte("browser-bound-device")))
	offline := fmt.Sprintf("%x", sha256.Sum256([]byte("browser-offline-device")))
	if err = os.WriteFile(state, []byte(fmt.Sprintf("{\"devices\":[{\"id\":\"fixture-online\",\"pin\":\"%s\",\"owner\":\"%s\"},{\"id\":\"fixture-offline\",\"pin\":\"%s\",\"owner\":\"%s\"}],\"retired\":[]}", pin, accounts[0], offline, accounts[0])), 0600); err != nil {
		t.Fatal(err)
	}
	bindings, err := newLiveBindings(state, reg.Registry())
	if err != nil {
		t.Fatal(err)
	}
	principal, err := parsePin(pin)
	if err != nil {
		t.Fatal(err)
	}
	p := &pairHTTP{origin: origin, owned: true, ownerUI: true, bindings: bindings, app: app, sessions: map[string]pairSession{}, adminRate: rate.NewLimiter(100, 100), deviceRate: rate.NewLimiter(100, 100), disconnect: func(transport.Principal) {}, online: func(p transport.Principal) bool { return p == principal }}
	p.queue, err = pairing.New(p.canPair)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := p.queue.Begin(pairing.Request{DeviceID: "fixture-new", Fingerprint: sha256.Sum256([]byte("browser-new-request"))})
	if err != nil {
		t.Fatal(err)
	}
	ownerDir := t.TempDir()
	if err = os.Chmod(ownerDir, 0700); err != nil {
		t.Fatal(err)
	}
	controller, err := owner.New(ownerDir, origin, app)
	if err != nil {
		t.Fatal(err)
	}
	app.EnableOwnerUI()
	app.EnableManagementUI(p.managementAccount)
	app.Register(mux)
	policy, ok := reg.DelegationPolicy(func(transport.Principal) (*transport.Session, bool) { return nil, false }, true)
	if !ok {
		t.Fatal("fixture delegation")
	}
	brokerDir := t.TempDir()
	if err := os.Chmod(brokerDir, 0700); err != nil {
		t.Fatal(err)
	}
	p.broker, err = mid.NewPersistentBroker(app, policy, filepath.Join(brokerDir, "oauth-clients.json"))
	if err != nil {
		t.Fatal(err)
	}
	p.broker.Register(mux)
	p.register(mux)
	controller.Register(mux)
	public.StartTLS()
	out := os.Getenv("CLOUDPIERCER_BROWSER_EVIDENCE")
	if out == "" {
		out = t.TempDir()
	}
	if err = os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	out, err = filepath.Abs(out)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../scripts/mid-web-ui-browser.cjs", origin, authOrigin, ticket.UserCode, out)
	log, err := cmd.CombinedOutput()
	t.Logf("%s", log)
	if err != nil {
		t.Fatal(err)
	}
}
