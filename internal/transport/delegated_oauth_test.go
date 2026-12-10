package transport_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func TestDelegatedOAuth(t *testing.T) { testDelegatedOAuth(t, "") }
func TestDelegatedOAuthRealDC(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY")
	}
	testDelegatedOAuth(t, entry)
}

// The remote OAuth and MCP client are real SDK components; only the upstream
// MID identity/session issuer is an isolated contract fixture.
func testDelegatedOAuth(t *testing.T, entry string) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	mux := http.NewServeMux()
	public := httptest.NewUnstartedServer(mux)
	defer public.Close()
	origin := "https://" + public.Listener.Addr().String()
	resource := origin + "/mcp"
	const appID = "app-delegation-test"
	const code = "isolated-MID-auth-code"
	midToken := "mas_v1." + strings.Repeat("a", 22) + "." + strings.Repeat("b", 43)
	expiry := time.Now().Add(20 * time.Minute).UTC().Truncate(time.Second)
	var midChallenge atomic.Value
	var revoked atomic.Bool
	identity := map[string]any{"issuer": mid.Issuer, "subject": "account-a", "audience": origin + "/oauth-client", "appId": appID, "expiresAt": expiry}
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/oauth/token":
			if r.ParseForm() != nil || r.PostForm.Get("code") != code || r.PostForm.Get("client_id") != origin+"/oauth-client" || r.PostForm.Get("redirect_uri") != origin+mid.CallbackPath {
				http.Error(w, "bad contract", 400)
				return
			}
			h := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(h[:]) != midChallenge.Load() {
				http.Error(w, "wrong upstream PKCE", 400)
				return
			}
			out := map[string]any{"access_token": midToken, "token_type": "Bearer", "expires_in": 1200}
			for k, v := range identity {
				out[k] = v
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/v1/oauth/application-session":
			if revoked.Load() || r.Header.Get("Authorization") != "Bearer "+midToken {
				http.Error(w, "revoked", 401)
				return
			}
			_ = json.NewEncoder(w).Encode(identity)
		default:
			http.NotFound(w, r)
		}
	}))
	defer issuer.Close()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	jwks, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{"kty": "OKP", "crv": "Ed25519", "use": "sig", "alg": "EdDSA", "kid": "test-key", "x": enc(pub)}}})
	verifier, err := mid.NewVerifier(appID, resource, jwks)
	if err != nil {
		t.Fatal(err)
	}
	sc, devCfg, pins := multiCredentials(t, 2)
	registry, err := gateway.NewMIDRegistry([]gateway.DeviceBinding{{ID: "a", Principal: pins[0]}, {ID: "b", Principal: pins[1]}}, []gateway.MIDGrant{{AccountID: "account-a", DeviceID: "terminal-a", Devices: []string{"b"}}}, verifier)
	if err != nil {
		t.Fatal(err)
	}
	// Third-party access to A must not implicitly inherit first-party B.
	if err := registry.ConfigureExternal([]gateway.ExternalGrant{{AccountID: "account-a", Devices: []string{"a"}}}); err != nil {
		t.Fatal(err)
	}
	srv, err := transport.NewServer(registry.Registry().TransportTLS(sc))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sd := make(chan error, 1)
	go func() { sd <- srv.Serve(ctx, l) }()
	defer func() { cancel(); <-sd }()
	path := filepath.Join(t.TempDir(), "fixture.txt")
	const marker = "delegated OAuth real tool marker"
	if err := os.WriteFile(path, []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	provider := fixtureProvider(t, ctx, entry, path)
	device, err := transport.NewDevice(l.Addr().String(), devCfg[0])
	if err != nil {
		t.Fatal(err)
	}
	dc, stop := context.WithCancel(ctx)
	dd := make(chan error, 1)
	go func() { dd <- device.Run(dc, provider.ServeWork) }()
	defer func() { stop(); <-dd }()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, ok := srv.Lookup(pins[0]); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("device offline")
		}
		time.Sleep(5 * time.Millisecond)
	}
	application, err := mid.NewApplication(appID, origin, issuer.URL, enc(make([]byte, 32)), 1, func(s string) bool { return s == "account-a" }, issuer.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	policy, ok := registry.DelegationPolicy(srv.Lookup, true)
	if !ok {
		t.Fatal("delegation not configured")
	}
	broker, err := mid.NewBroker(application, policy)
	if err != nil {
		t.Fatal(err)
	}
	application.Register(mux)
	broker.Register(mux)
	mux.Handle("/mcp", broker.Protect(registry.Handler(srv.Lookup, true, broker.Challenge())))
	public.StartTLS()
	browser := *public.Client()
	browser.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var clientID string
	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "SDK OAuth test", RedirectURIs: []string{"http://127.0.0.1:12345/callback"}, ApplicationType: "native", TokenEndpointAuthMethod: "none", GrantTypes: []string{"authorization_code", "refresh_token"},
		}},
		Client: public.Client(), RequestRefreshToken: true,
		AuthorizationCodeFetcher: func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			authURL, err := url.Parse(args.URL)
			if err != nil {
				return nil, err
			}
			clientID = authURL.Query().Get("client_id")
			start, err := browser.Get(args.URL)
			if err != nil {
				return nil, err
			}
			start.Body.Close()
			loc, err := start.Location()
			if err != nil || start.StatusCode != 303 || loc.Host != strings.TrimPrefix(issuer.URL, "https://") {
				t.Fatalf("wrong MID login redirect: %v %v", start.StatusCode, err)
			}
			midChallenge.Store(loc.Query().Get("code_challenge"))
			cookies := start.Cookies()
			if len(cookies) != 1 {
				t.Fatal("missing login flow cookie")
			}
			cb, err := http.NewRequestWithContext(ctx, "GET", origin+mid.CallbackPath+"?"+url.Values{"state": {loc.Query().Get("state")}, "code": {code}}.Encode(), nil)
			if err != nil {
				return nil, err
			}
			cb.AddCookie(cookies[0])
			res, err := browser.Do(cb)
			if err != nil {
				return nil, err
			}
			content, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != 200 || !strings.Contains(string(content), "<li>a</li>") || strings.Contains(string(content), "<li>b</li>") {
				t.Fatalf("consent scope: %d %s", res.StatusCode, content)
			}
			var consent *http.Cookie
			for _, c := range res.Cookies() {
				if c.Name == "__Host-cloudpiercer-consent" {
					consent = c
				}
			}
			if consent == nil {
				t.Fatal("missing consent cookie")
			}
			approval, err := http.NewRequestWithContext(ctx, "POST", origin+"/oauth/consent", strings.NewReader(url.Values{"nonce": {consent.Value}, "decision": {"allow"}}.Encode()))
			if err != nil {
				return nil, err
			}
			approval.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			approval.AddCookie(consent)
			done, err := browser.Do(approval)
			if err != nil {
				return nil, err
			}
			done.Body.Close()
			final, err := done.Location()
			if err != nil || done.StatusCode != 303 {
				t.Fatalf("authorization failed: %d %v", done.StatusCode, err)
			}
			return &auth.AuthorizationResult{Code: final.Query().Get("code"), State: final.Query().Get("state"), Iss: final.Query().Get("iss")}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Let the SDK negotiate 401 discovery, DCR, PKCE and token exchange.
	session, err := mcp.NewClient(&mcp.Implementation{Name: "real SDK OAuth client", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: resource, HTTPClient: public.Client(), OAuthHandler: handler, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		r, e := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r == nil || r.IsError {
			t.Fatalf("call %s: %v %v", name, r, e)
		}
		return r
	}
	r := call("list_devices", map[string]any{})
	raw, _ := json.Marshal(r)
	if !strings.Contains(string(raw), `device_id\":\"a`) || strings.Contains(string(raw), `device_id\":\"b`) {
		t.Fatalf("wrong directory: %s", raw)
	}
	r = call("call_device_tool", map[string]any{"device_id": "a", "name": "read_file", "arguments": map[string]any{"path": path}})
	raw, _ = json.Marshal(r)
	if !strings.Contains(string(raw), marker) {
		t.Fatalf("wrong tool result: %s", raw)
	}
	foreign, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": "b", "name": "read_file", "arguments": map[string]any{"path": path}}})
	if err == nil && foreign != nil && !foreign.IsError {
		t.Fatal("inherited MID terminal grant")
	}
	ts, err := handler.TokenSource(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token, err := ts.Token()
	if err != nil || token.RefreshToken == "" || token.AccessToken == midToken {
		t.Fatal("invalid resource credentials")
	}
	check := func(bearer string, want int) {
		t.Helper()
		req, _ := http.NewRequest("GET", resource, nil)
		req.Header.Set("Authorization", "Bearer "+bearer)
		resp, e := browser.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("HTTP status %d want %d", resp.StatusCode, want)
		}
	}
	check(midToken, 401)
	check(token.RefreshToken, 401)
	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {token.RefreshToken}, "resource": {resource}}
	post := func(path string, values url.Values) (int, []byte) {
		t.Helper()
		resp, e := browser.PostForm(origin+path, values)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, data
	}
	refresh.Set("resource", "https://foreign.invalid/mcp")
	if status, _ := post("/token", refresh); status != 400 {
		t.Fatal("cross-resource refresh accepted")
	}
	refresh.Set("resource", resource)
	status, data := post("/token", refresh)
	if status != 200 {
		t.Fatalf("refresh failed: %d %s", status, data)
	}
	var rotated struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	if json.Unmarshal(data, &rotated) != nil || rotated.Access == "" || rotated.Refresh == "" || rotated.Access == token.AccessToken || rotated.Refresh == token.RefreshToken {
		t.Fatal("rotation failed")
	}
	check(token.AccessToken, 401)
	revoked.Store(true)
	check(rotated.Access, 401)
	revoked.Store(false)
	if status, _ := post("/token", refresh); status != 400 {
		t.Fatal("refresh replay accepted")
	}
	check(rotated.Access, 401)
	refresh.Set("refresh_token", rotated.Refresh)
	if status, _ := post("/token", refresh); status != 400 {
		t.Fatal("refresh replay did not revoke family")
	}
	// A fresh independent grant is needed after revocation; exercise actual
	// client-side reauthorization instead of bypassing the consent flow.
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_devices", Arguments: map[string]any{}}); err != nil {
		t.Fatalf("SDK reauthorization: %v", err)
	}
	ts, err = handler.TokenSource(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := ts.Token()
	if err != nil || fresh.AccessToken == rotated.Access {
		t.Fatal("fresh grant unavailable")
	}
	if status, _ := post("/revoke", url.Values{"client_id": {clientID}, "token": {fresh.RefreshToken}}); status != 200 {
		t.Fatal("explicit revocation failed")
	}
	check(fresh.AccessToken, 401)
	refresh.Set("refresh_token", fresh.RefreshToken)
	if status, _ := post("/token", refresh); status != 400 {
		t.Fatal("revoked refresh accepted")
	}

	t.Log("SDK OAuth discovery/DCR/PKCE/consent, real MCP device call, independent policy, refresh rotation and revocation")
}
