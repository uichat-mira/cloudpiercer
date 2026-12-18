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
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func TestDelegatedOAuth(t *testing.T)      { testDelegatedOAuth(t, "", false) }
func TestOwnedDelegatedOAuth(t *testing.T) { testDelegatedOAuth(t, "", true) }
func TestDelegatedOAuthRealDC(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY")
	}
	testDelegatedOAuth(t, entry, false)
}
func TestOwnedDelegatedOAuthRealDC(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY")
	}
	testDelegatedOAuth(t, entry, true)
}

type delegatedBearer struct {
	token string
	base  http.RoundTripper
}

func (b delegatedBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}

// The remote OAuth and MCP client are real SDK components; only the upstream
// MID identity/session issuer is an isolated contract fixture.
func testDelegatedOAuth(t *testing.T, entry string, owned bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var activeMux atomic.Pointer[http.ServeMux]
	public := httptest.NewUnstartedServer(http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { activeMux.Load().ServeHTTP(w, r) })))
	defer public.Close()
	origin := "https://" + public.Listener.Addr().String()
	resource := origin + "/mcp"
	const appID = "app-delegation-test"
	const code = "isolated-MID-auth-code"
	midToken := "mas_v1." + strings.Repeat("a", 22) + "." + strings.Repeat("b", 43)
	midRefresh := "mar_v1." + strings.Repeat("c", 22) + "." + strings.Repeat("d", 43)
	midAbsolute := time.Now().Add(365 * 24 * time.Hour).UTC().Truncate(time.Second)
	midIdle := time.Now().Add(90 * 24 * time.Hour).UTC().Truncate(time.Second)
	expiry := time.Now().Add(20 * time.Minute).UTC().Truncate(time.Second)
	var midChallenge atomic.Value
	var managementLogin atomic.Bool
	var revoked atomic.Bool
	var issuerRequests atomic.Int64
	var subject atomic.Value
	subject.Store("account-a")
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuerRequests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		identity := map[string]any{"issuer": mid.Issuer, "subject": subject.Load().(string), "audience": origin + "/oauth-client", "appId": appID, "expiresAt": expiry}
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
			out := map[string]any{"access_token": midToken, "token_type": "Bearer", "expires_in": 1200, "scope": "offline_access", "refresh_token": midRefresh, "refreshExpiresAt": midIdle, "refreshAbsoluteExpiresAt": midAbsolute}
			if managementLogin.Load() {
				for _, key := range []string{"scope", "refresh_token", "refreshExpiresAt", "refreshAbsoluteExpiresAt"} {
					delete(out, key)
				}
			}
			for k, v := range identity {
				out[k] = v
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/v1/oauth/application-session":
			if revoked.Load() || r.Header.Get("Authorization") != "Bearer "+midToken {
				w.WriteHeader(401)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "OAUTH_REAUTH_REQUIRED"}})
				return
			}
			_ = json.NewEncoder(w).Encode(identity)
		case "/v1/oauth/application-session/services":
			if revoked.Load() || r.Header.Get("Authorization") != "Bearer "+midToken {
				w.WriteHeader(401)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "OAUTH_REAUTH_REQUIRED"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"services": []any{map[string]any{"appId": appID, "serviceId": mid.ServiceID, "resource": resource, "scopes": []string{mid.Scope}, "revision": 1, "manifestRevision": 1}}})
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
	sc, devCfg, pins := multiCredentials(t, 4)
	bindings := []gateway.DeviceBinding{
		{ID: "a", Principal: pins[0], Owner: "account-a"},
		{ID: "b", Principal: pins[1], Owner: "account-b"},
	}
	var registry *gateway.MIDRegistry
	if owned {
		registry, err = gateway.NewOwnedMIDRegistry(verifier)
		if err == nil {
			_, err = registry.Registry().ReplacePinSnapshot(bindings, nil)
		}
	} else {
		registry, err = gateway.NewMIDRegistry(bindings, []gateway.MIDGrant{{AccountID: "account-a", DeviceID: "terminal-a", Devices: []string{"b"}}}, verifier)
		if err == nil {
			err = registry.ConfigureExternal([]gateway.ExternalGrant{{AccountID: "account-a", Devices: []string{"a"}}})
		}
	}
	if err != nil {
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
	application, err := mid.NewApplication(appID, origin, issuer.URL, enc(make([]byte, 32)), 1, func(s string) bool { return owned || s == "account-a" }, issuer.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	policy, ok := registry.DelegationPolicy(srv.Lookup, true)
	if !ok {
		t.Fatal("delegation not configured")
	}
	stateDir := filepath.Join(t.TempDir(), "private-state")
	if err := secretfile.Mkdir(stateDir); err != nil {
		t.Fatal(err)
	}
	var broker *mid.Broker
	restart := func() {
		t.Helper()
		var err error
		if owned {
			broker, err = mid.NewPersistentBroker(application, policy, filepath.Join(stateDir, "oauth-clients.json"))
		} else {
			broker, err = mid.NewBroker(application, policy)
		}
		if err != nil {
			t.Fatal(err)
		}
		mux := http.NewServeMux()
		application.Register(mux)
		broker.Register(mux)
		mux.Handle("/mcp", broker.Protect(registry.Handler(srv.Lookup, true, broker.Challenge())))
		activeMux.Store(mux)
	}
	restart()
	public.StartTLS()
	browser := *public.Client()
	browser.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var clientID string
	consentDevices := []string{"a"}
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
			if loc.Query().Get("scope") != "offline_access" {
				t.Fatal("delegated refresh requires MID offline_access")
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
			if res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), "/oauth/consent?flow=") {
				t.Fatalf("callback must redirect to clean consent URL: %d", res.StatusCode)
			}
			var consent *http.Cookie
			for _, c := range res.Cookies() {
				if strings.HasPrefix(c.Name, "__Host-cloudpiercer-consent-") {
					consent = c
				}
			}
			res.Body.Close()
			if consent == nil {
				t.Fatal("missing consent cookie")
			}
			show, err := http.NewRequestWithContext(ctx, "GET", origin+res.Header.Get("Location"), nil)
			if err != nil {
				return nil, err
			}
			show.AddCookie(consent)
			res, err = browser.Do(show)
			if err != nil {
				return nil, err
			}
			content, _ := io.ReadAll(res.Body)
			res.Body.Close()
			deviceAttr := `name="device" value="`
			if owned {
				deviceAttr = `data-device="`
				if !strings.Contains(string(content), `name="scope" value="account"`) || strings.Contains(string(content), `name="device"`) {
					t.Fatal("account consent must disclose account scope without a device picker")
				}
			}
			if res.StatusCode != 200 || strings.Contains(string(content), deviceAttr+`b"`) {
				t.Fatalf("consent scope: %d %s", res.StatusCode, content)
			}
			for _, id := range []string{"a", "c"} {
				want := false
				for _, allowed := range consentDevices {
					want = want || id == allowed
				}
				if strings.Contains(string(content), deviceAttr+id+`"`) != want {
					t.Fatalf("consent scope for %s: %s", id, content)
				}
			}
			proof := regexp.MustCompile("name=\"proof\" value=\"([A-Za-z0-9_-]{43})\"").FindStringSubmatch(string(content))
			if len(proof) != 2 {
				t.Fatal("missing rendered consent proof")
			}
			form := url.Values{"proof": {proof[1]}, "flow": {strings.TrimPrefix(consent.Name, "__Host-cloudpiercer-consent-")}, "decision": {"allow"}}
			if owned {
				form.Set("scope", "account")
			} else {
				form["device"] = consentDevices
			}
			approval, err := http.NewRequestWithContext(ctx, "POST", origin+"/oauth/consent", strings.NewReader(form.Encode()))
			if err != nil {
				return nil, err
			}
			approval.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			approval.Header.Set("Origin", origin)
			approval.AddCookie(consent)
			done, err := browser.Do(approval)
			if err != nil {
				return nil, err
			}
			done.Body.Close()
			final, err := url.Parse(strings.TrimPrefix(done.Header.Get("Refresh"), "0; url="))
			if err != nil || done.StatusCode != 200 || done.Header.Get("Location") != "" {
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
	if err != nil || token.RefreshToken == "" || token.AccessToken == midToken || token.Expiry.After(expiry) || time.Until(token.Expiry) > 300*time.Second {
		t.Fatal("invalid resource credentials or lifetime")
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
	if owned {
		restart()
		if got := broker.Authorizations("account-a"); len(got) != 1 || len(got[0].Devices) != 1 || got[0].Devices[0] != "a" || len(broker.Authorizations("account-b")) != 0 {
			t.Fatalf("restored authorization directory incorrect: %v", got)
		}
		// Simulate an ordinary verified management login once, then issue and
		// rotate static bearers synchronously, without another consent flow.
		var login mid.Login
		start := httptest.NewRecorder()
		application.BeginManagementLogin(start, httptest.NewRequest("GET", origin+"/pair/verify", nil),
			func(_ http.ResponseWriter, _ *http.Request, l mid.Login) { login = l })
		loc, e := url.Parse(start.Header().Get("Location"))
		if e != nil || start.Code != 303 || loc.Query().Get("scope") != "" {
			t.Fatal("management login must not ask for offline access")
		}
		midChallenge.Store(loc.Query().Get("code_challenge"))
		managementLogin.Store(true)
		cb := httptest.NewRequest("GET", origin+mid.CallbackPath+"?"+url.Values{"state": {loc.Query().Get("state")}, "code": {code}}.Encode(), nil)
		for _, cookie := range start.Result().Cookies() {
			cb.AddCookie(cookie)
		}
		application.ServeHTTP(httptest.NewRecorder(), cb)
		managementLogin.Store(false)
		if login.Subject != "account-a" {
			t.Fatal("management login failed")
		}
		issuePAT := func(replace string) mid.PATResult {
			t.Helper()
			result, err := broker.IssuePAT(login.Subject, mid.PATRequest{Name: "Static fixture", Days: 30, ReplaceID: replace})
			if err != nil || result.Token == "" {
				t.Fatal("direct PAT issuance failed", err)
			}
			return result
		}
		// After successful login the identity provider can be unavailable.
		beforePAT := issuerRequests.Load()
		revoked.Store(true)
		pat := issuePAT("")
		// Use a client with no OAuth handler, just a static HTTP header.
		patCall := func(token, version string) {
			t.Helper()
			httpClient := *public.Client()
			httpClient.Transport = delegatedBearer{token: token, base: httpClient.Transport}
			ps, e := mcp.NewClient(&mcp.Implementation{Name: "static bearer fixture", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: resource, HTTPClient: &httpClient, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: version})
			if e != nil {
				t.Fatal("static MCP initialization failed", e)
			}
			defer ps.Close()
			tools, e := ps.ListTools(ctx, nil)
			if e != nil || len(tools.Tools) == 0 {
				t.Fatal("static MCP discovery failed", e)
			}
			r, e := ps.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": "a", "name": "read_file", "arguments": map[string]any{"path": path}}})
			raw, _ := json.Marshal(r)
			if e != nil || r == nil || r.IsError || !strings.Contains(string(raw), marker) {
				t.Fatal("static MCP file read failed", e)
			}
			r, e = ps.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": "b", "name": "read_file", "arguments": map[string]any{"path": path}}})
			if e == nil && r != nil && !r.IsError {
				t.Fatal("PAT accessed foreign device")
			}
		}
		patCall(pat.Token, "2026-07-28")
		patCall(pat.Token, "2025-11-25")
		restart()
		patCall(pat.Token, "2026-07-28")
		patCall(pat.Token, "2025-11-25")
		if got := broker.Authorizations("account-a"); len(got) != 2 || len(broker.Authorizations("account-b")) != 0 {
			t.Fatal("PAT not in unified owner ledger")
		}
		if err := broker.RevokeAuthorization("account-b", pat.ID); err == nil {
			t.Fatal("foreign PAT revoke accepted")
		}
		replacement := issuePAT(pat.ID)
		check(pat.Token, 401)
		patCall(replacement.Token, "2026-07-28")
		patCall(replacement.Token, "2025-11-25")
		if err := broker.RevokeAuthorization("account-a", replacement.ID); err != nil {
			t.Fatal(err)
		}
		restart()
		check(replacement.Token, 401)
		if issuerRequests.Load() != beforePAT {
			t.Fatal("PAT traffic depended on MID")
		}
		revoked.Store(false)
		t.Log("PAT static MCP discovery/read, restart, replace and independent revoke verified without MID calls")
		// The same SDK session must continue to invoke its approved device.
		r := call("call_device_tool", map[string]any{"device_id": "a", "name": "read_file", "arguments": map[string]any{"path": path}})
		raw, _ := json.Marshal(r)
		if !strings.Contains(string(raw), marker) {
			t.Fatal("restored access could not invoke device")
		}
	}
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
	if owned {
		restart()
	}
	check(token.AccessToken, 401)
	revoked.Store(true)
	check(rotated.Access, 401)
	revoked.Store(false)
	if status, _ := post("/token", refresh); status != 400 {
		t.Fatal("refresh replay accepted")
	}
	if owned {
		restart()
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
	if owned {
		pat, err := broker.IssuePAT("account-a", mid.PATRequest{Name: "live devices", Days: 30})
		if err != nil {
			t.Fatal(err)
		}
		bindings = append(bindings, gateway.DeviceBinding{ID: "c", Principal: pins[2], Owner: "account-a"})
		if _, err := registry.Registry().ReplacePinSnapshot(bindings, nil); err != nil {
			t.Fatal(err)
		}
		assertDevices := func(r *mcp.CallToolResult, want []string) {
			t.Helper()
			var devices []struct {
				ID string `json:"device_id"`
			}
			if err := json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &devices); err != nil {
				t.Fatal(err)
			}
			if len(devices) != len(want) {
				t.Fatalf("device set: %v want %v", devices, want)
			}
			for i, id := range want {
				if devices[i].ID != id {
					t.Fatalf("device set: %v want %v", devices, want)
				}
			}
		}
		deviceList := func(want []string) {
			t.Helper()
			assertDevices(call("list_devices", map[string]any{}), want)
			for _, grant := range broker.Authorizations("account-a") {
				if !slices.Equal(grant.Devices, want) {
					t.Fatalf("%s management scope: %v want %v", grant.Kind, grant.Devices, want)
				}
			}
			hc := *public.Client()
			hc.Transport = delegatedBearer{token: pat.Token, base: hc.Transport}
			ps, err := mcp.NewClient(&mcp.Implementation{Name: "live PAT", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: resource, HTTPClient: &hc, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
			if err != nil {
				t.Fatal(err)
			}
			defer ps.Close()
			r, err := ps.CallTool(ctx, &mcp.CallToolParams{Name: "list_devices", Arguments: map[string]any{}})
			if err != nil || r == nil || r.IsError {
				t.Fatal("PAT list_devices", err)
			}
			assertDevices(r, want)
		}
		reject := func(id string) {
			t.Helper()
			r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": id, "name": "read_file", "arguments": map[string]any{"path": path}}})
			if err == nil && r != nil && !r.IsError {
				t.Fatalf("unexpected access to %s", id)
			}
			if err == nil || !strings.Contains(err.Error(), "device not authorized") {
				t.Fatalf("expected authorization denial for %s, got %v %v", id, r, err)
			}
		}
		deviceList([]string{"a", "c"})
		reject("b")
		retired := []gateway.DeviceBinding{bindings[0]}
		bindings[0].Principal = transport.Principal{}
		removed, err := registry.Registry().ReplacePinSnapshot(bindings, retired)
		if err != nil || len(removed) != 1 || removed[0] != pins[0] {
			t.Fatalf("retirement: %v %v", removed, err)
		}
		for _, p := range removed {
			srv.Disconnect(p)
		}
		deviceList([]string{"c"})
		reject("a")
		bindings[0].Principal = pins[3]
		if _, err := registry.Registry().ReplacePinSnapshot(bindings, retired); err != nil {
			t.Fatal(err)
		}
		replacement, err := transport.NewDevice(l.Addr().String(), devCfg[3])
		if err != nil {
			t.Fatal(err)
		}
		replacementCtx, replacementStop := context.WithCancel(ctx)
		replacementDone := make(chan error, 1)
		go func() { replacementDone <- replacement.Run(replacementCtx, provider.ServeWork) }()
		defer func() { replacementStop(); <-replacementDone }()
		for deadline := time.Now().Add(5 * time.Second); ; {
			if _, ok := srv.Lookup(pins[3]); ok {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("replacement offline")
			}
			time.Sleep(5 * time.Millisecond)
		}
		restart()
		deviceList([]string{"a", "c"})
		reject("b")
		result := call("call_device_tool", map[string]any{"device_id": "a", "name": "read_file", "arguments": map[string]any{"path": path}})
		raw, _ := json.Marshal(result)
		if !strings.Contains(string(raw), marker) {
			t.Fatal("existing grant did not reach the newly paired credential")
		}
		next, err := broker.IssuePAT("account-a", mid.PATRequest{ReplaceID: pat.ID})
		if err != nil {
			t.Fatal(err)
		}
		check(pat.Token, 401)
		if err := broker.RevokeAuthorization("account-a", next.ID); err != nil {
			t.Fatal(err)
		}
		// Refresh preserves the account scope.
		refresh.Set("refresh_token", fresh.RefreshToken)
		status, data := post("/token", refresh)
		if status != 200 {
			t.Fatalf("restricted grant refresh: %d", status)
		}
		var restricted struct {
			Access  string `json:"access_token"`
			Refresh string `json:"refresh_token"`
		}
		if err := json.Unmarshal(data, &restricted); err != nil || restricted.Access == "" || restricted.Refresh == "" {
			t.Fatal("restricted refresh failed")
		}
		client, err := mcp.NewClient(&mcp.Implementation{Name: "refreshed grant", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: resource, HTTPClient: &http.Client{Transport: delegatedBearer{token: restricted.Access, base: public.Client().Transport}}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
		if err != nil {
			t.Fatal(err)
		}
		r, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "list_devices", Arguments: map[string]any{}})
		client.Close()
		if err != nil || r == nil || r.IsError {
			t.Fatalf("refresh failed: %v %v", r, err)
		}
		assertDevices(r, []string{"a", "c"})
		fresh.AccessToken, fresh.RefreshToken = restricted.Access, restricted.Refresh
		consentDevices = []string{"a", "c"}
	}
	if owned {
		grants := broker.Authorizations("account-a")
		if len(grants) != 1 {
			t.Fatalf("expected one authorization: %v", grants)
		}
		if err := broker.RevokeAuthorization("account-b", grants[0].ID); err != mid.ErrAuthorizationNotFound {
			t.Fatal("foreign account revoked grant")
		}
		if err := broker.RevokeAuthorization("account-a", grants[0].ID); err != nil {
			t.Fatal(err)
		}
		restart()
		if len(broker.Authorizations("account-a")) != 0 {
			t.Fatal("revocation lost on restart")
		}
	} else if status, _ := post("/revoke", url.Values{"client_id": {clientID}, "token": {fresh.RefreshToken}}); status != 200 {
		t.Fatal("explicit revocation failed")
	}
	check(fresh.AccessToken, 401)
	refresh.Set("refresh_token", fresh.RefreshToken)
	if status, _ := post("/token", refresh); status != 400 {
		t.Fatal("revoked refresh accepted")
	}

	if owned {
		r := call("call_device_tool", map[string]any{"device_id": "a", "name": "read_file", "arguments": map[string]any{"path": path}})
		data, _ := json.Marshal(r)
		if !strings.Contains(string(data), marker) {
			t.Fatalf("new consent did not authorize the replacement: %s", data)
		}
		ch := sha256.Sum256([]byte(strings.Repeat("v", 43)))
		query := url.Values{"client_id": {clientID}, "redirect_uri": {"http://127.0.0.1:12345/callback"}, "response_type": {"code"}, "scope": {mid.Scope}, "state": {"denial-state"}, "code_challenge": {enc(ch[:])}, "code_challenge_method": {"S256"}, "resource": {resource}}
		begin := func() *http.Response {
			t.Helper()
			start, err := browser.Get(origin + "/authorize?" + query.Encode())
			if err != nil {
				t.Fatal(err)
			}
			start.Body.Close()
			loc, err := start.Location()
			if err != nil || start.StatusCode != 303 || len(start.Cookies()) != 1 {
				t.Fatalf("denial flow start %d %v", start.StatusCode, err)
			}
			if loc.Query().Get("scope") != "offline_access" {
				t.Fatal("delegated refresh requires MID offline_access")
			}
			midChallenge.Store(loc.Query().Get("code_challenge"))
			req, err := http.NewRequest("GET", origin+mid.CallbackPath+"?"+url.Values{"state": {loc.Query().Get("state")}, "code": {code}}.Encode(), nil)
			if err != nil {
				t.Fatal(err)
			}
			req.AddCookie(start.Cookies()[0])
			res, err := browser.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), "/oauth/consent?flow=") {
				return res
			}
			var consent *http.Cookie
			for _, c := range res.Cookies() {
				if strings.HasPrefix(c.Name, "__Host-cloudpiercer-consent-") {
					consent = c
				}
			}
			res.Body.Close()
			if consent == nil {
				t.Fatal("missing consent cookie")
			}
			show, err := http.NewRequest("GET", origin+res.Header.Get("Location"), nil)
			if err != nil {
				t.Fatal(err)
			}
			show.AddCookie(consent)
			res, err = browser.Do(show)
			if err != nil {
				t.Fatal(err)
			}
			// Preserve callback cookie for the fixture caller, without
			// making the actual page issue a new session cookie.
			res.Header.Add("Set-Cookie", consent.String())
			return res
		}
		denied := func(res *http.Response) {
			t.Helper()
			defer res.Body.Close()
			var loc *url.URL
			var err error
			switch res.StatusCode {
			case 200:
				loc, err = url.Parse(strings.TrimPrefix(res.Header.Get("Refresh"), "0; url="))
			case 303: // no-device rejection before the consent page
				loc, err = res.Location()
			default:
				t.Fatalf("unexpected denial status: %d", res.StatusCode)
			}
			if err != nil || loc.Host != "127.0.0.1:12345" || loc.Query().Get("error") != "access_denied" || loc.Query().Get("state") != "denial-state" || loc.Query().Has("code") {
				t.Fatalf("expected OAuth access_denied redirect: %d %v", res.StatusCode, err)
			}
		}
		res := begin()
		content, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 {
			t.Fatalf("expected consent: %d", res.StatusCode)
		}
		var cookie *http.Cookie
		for _, c := range res.Cookies() {
			if strings.HasPrefix(c.Name, "__Host-cloudpiercer-consent-") {
				cookie = c
			}
		}
		if cookie == nil {
			t.Fatal("consent cookie missing")
		}
		proof := regexp.MustCompile("name=\"proof\" value=\"([A-Za-z0-9_-]{43})\"").FindStringSubmatch(string(content))
		if len(proof) != 2 {
			t.Fatal("missing rendered denial proof")
		}
		req, err := http.NewRequest("POST", origin+"/oauth/consent", strings.NewReader(url.Values{"proof": {proof[1]}, "flow": {strings.TrimPrefix(cookie.Name, "__Host-cloudpiercer-consent-")}, "decision": {"deny"}}.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		req.AddCookie(cookie)
		res, err = browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 {
			t.Fatal("explicit denial did not use return document", res.StatusCode)
		}
		denied(res)
		subject.Store("account-without-devices")
		denied(begin())
	}
	t.Log("SDK OAuth discovery/DCR/PKCE/consent, real MCP device call, independent policy, refresh rotation and revocation")
}
