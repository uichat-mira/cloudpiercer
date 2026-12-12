package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/owner"
	"github.com/uichat-mira/cloudpiercer/internal/pairing"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
	"golang.org/x/time/rate"
)

// This fixture exercises only the management and durable-state boundaries.
// The synthetic fingerprints are not credentials and are never used for TLS.
func managementFixture(t *testing.T) (*liveBindings, func() *gateway.Registry) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bindings.json")
	if err := os.WriteFile(path, []byte(`{"devices":[{"id":"win","pin":""},{"id":"other","pin":""}],"retired":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	registry := func() *gateway.Registry {
		t.Helper()
		r, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "win"}, {ID: "other"}}, []gateway.ConsumerGrant{{TokenHash: sha256.Sum256([]byte("Bearer consumer-fixture")), Devices: []string{"win"}}})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	b, err := newLiveBindings(path, registry())
	if err != nil {
		t.Fatal(err)
	}
	return b, registry
}
func TestManagedBindingOwnership(t *testing.T) {
	b, registry := managementFixture(t)
	a := fmt.Sprintf("%x", sha256.Sum256([]byte("synthetic-a")))
	other := fmt.Sprintf("%x", sha256.Sum256([]byte("synthetic-other")))
	var retired []transport.Principal
	disconnect := func(p transport.Principal) { retired = append(retired, p) }
	if err := b.change("win", "owner", "", a, disconnect); err != nil {
		t.Fatal(err)
	}
	if err := b.change("win", "foreign", a, "", disconnect); err == nil {
		t.Fatal("foreign owner revoked")
	}
	if err := b.change("win", "owner", "", other, disconnect); err == nil {
		t.Fatal("active binding overwritten")
	}
	if err := b.change("win", "owner", a, "", disconnect); err != nil {
		t.Fatal(err)
	}
	if len(retired) != 1 {
		t.Fatal("expected one disconnect")
	}
	restarted, err := newLiveBindings(b.path, registry())
	if err != nil {
		t.Fatal(err)
	}
	slot, ok := restarted.slot("win")
	if !ok || slot.Owner != "owner" || *slot.Pin != "" {
		t.Fatal("revocation or owner lost")
	}
	if err = restarted.change("win", "foreign", "", other, disconnect); err == nil {
		t.Fatal("owner reassigned")
	}
	if err = restarted.change("win", "owner", "", a, disconnect); err == nil {
		t.Fatal("retired fingerprint reused")
	}
	// An accidental external edit must not silently overwrite the durable state.
	raw, err := os.ReadFile(b.path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(b.path, append(raw, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if err = restarted.change("win", "owner", "", other, disconnect); err == nil {
		t.Fatal("external edit overwritten")
	}
	slot, _ = restarted.slot("win")
	if *slot.Pin != "" {
		t.Fatal("failed persistence changed live slot")
	}
}
func TestManagementHTTPBoundaries(t *testing.T) {
	b, _ := managementFixture(t)
	q, err := pairing.New(func(subject, id string) bool { return subject == "owner" && id == "win" })
	if err != nil {
		t.Fatal(err)
	}
	p := &pairHTTP{origin: "https://fixture.invalid", owner: "owner", admin: sha256.Sum256([]byte("management-fixture")), slots: map[string]bool{"win": true}, queue: q, bindings: b, adminRate: rate.NewLimiter(100, 100), deviceRate: rate.NewLimiter(100, 100), disconnect: func(transport.Principal) {}}
	req := pairing.Request{DeviceID: "win", Fingerprint: sha256.Sum256([]byte("synthetic request"))}
	ticket, err := q.Begin(req)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, scheme, origin string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, p.origin+path, strings.NewReader(form.Encode()))
		switch scheme {
		case "admin":
			r.SetBasicAuth("owner", "management-fixture")
		case "foreign":
			r.SetBasicAuth("foreign", "management-fixture")
		case "consumer":
			r.Header.Set("Authorization", "Bearer consumer-fixture")
		}
		r.Header.Set("Origin", origin)
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		return w
	}
	review := "/pair/verify?code=" + url.QueryEscape(ticket.UserCode)
	for _, auth := range []string{"", "consumer", "foreign"} {
		if w := call("GET", review, auth, "", nil); w.Code != 401 {
			t.Fatal("unauthorized review", w.Code)
		}
	}
	fp := hex.EncodeToString(req.Fingerprint[:])
	w := call("GET", review, "admin", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), fp) {
		t.Fatal("review failed", w.Code)
	}
	if w.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatal("native form must preserve same-origin Origin", w.Header().Get("Referrer-Policy"))
	}
	form := url.Values{"code": {ticket.UserCode}, "id": {"win"}, "fingerprint": {fp}}
	for _, origin := range []string{"https://foreign.invalid", "null", ""} {
		if w = call("POST", "/pair/approve", "admin", origin, form); w.Code != 403 {
			t.Fatal("untrusted approval origin", origin, w.Code)
		}
	}
	form.Set("id", "other")
	if w = call("POST", "/pair/approve", "admin", p.origin, form); w.Code != 403 {
		t.Fatal("wrong slot", w.Code)
	}
	form.Set("id", "win")
	if w = call("POST", "/pair/approve", "admin", p.origin, form); w.Code != 200 {
		t.Fatal("approval failed", w.Code)
	}
	// The browser approval itself may not bind anything.
	if slot, _ := b.slot("win"); *slot.Pin != "" {
		t.Fatal("approval mutated registry")
	}
	wrong := req
	wrong.Fingerprint[0] ^= 1
	if _, err = q.Claim(ticket.PollSecret, wrong); err == nil {
		t.Fatal("request substitution accepted")
	}
	time.Sleep(2100 * time.Millisecond)
	a, err := q.Claim(ticket.PollSecret, req)
	if err != nil || a.Subject != "owner" || a.Request != req {
		t.Fatal("association claim failed", err)
	}
	if _, err = q.Claim(ticket.PollSecret, req); err == nil {
		t.Fatal("association replay accepted")
	}
	if w = call("POST", "/pair/start", "admin", p.origin, nil); w.Code != 400 {
		t.Fatal("browser device start accepted", w.Code)
	}
	if w = call(http.MethodGet, "/pair/poll", "", "", nil); w.Code != 400 {
		t.Fatal("GET poll accepted", w.Code)
	}
	// Device cards reflect the current authoritative binding and connection.
	boundPin := fmt.Sprintf("%x", sha256.Sum256([]byte("bound-test-pin")))
	foreignPin := fmt.Sprintf("%x", sha256.Sum256([]byte("foreign-test-pin")))
	if err := b.change("win", "owner", "", boundPin, p.disconnect); err != nil {
		t.Fatal(err)
	}
	if err := b.change("other", "foreign", "", foreignPin, p.disconnect); err != nil {
		t.Fatal(err)
	}
	w = call("GET", "/pair/verify", "admin", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "离线") || strings.Contains(w.Body.String(), foreignPin) || strings.Contains(w.Body.String(), ">other<") {
		t.Fatal("offline or foreign slot presentation", w.Code)
	}
	want, err := parsePin(boundPin)
	if err != nil {
		t.Fatal(err)
	}
	p.online = func(principal transport.Principal) bool { return principal == want }
	w = call("GET", "/pair/verify", "admin", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), ">在线<") || !strings.Contains(w.Body.String(), boundPin) {
		t.Fatal("online state not rendered", w.Code)
	}
	w = call("POST", "/pair/revoke", "admin", p.origin, url.Values{"id": {"win"}, "fingerprint": {boundPin}})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "设备已撤销") {
		t.Fatal("actual revoke failed", w.Code)
	}
	w = call("GET", "/pair/verify", "admin", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "未配对") || strings.Contains(w.Body.String(), boundPin) {
		t.Fatal("revoked state not reflected", w.Code)
	}
}

// Actual application PKCE and session readback against an isolated MID
// contract fixture. This test stops at authorization; no credential issuance.
func TestMIDPairManagementSession(t *testing.T)      { testMIDPairManagementSession(t, false) }
func TestOwnedMIDPairManagementSession(t *testing.T) { testMIDPairManagementSession(t, true) }

func testMIDPairManagementSession(t *testing.T, owned bool) {
	const origin = "https://piercer.example"
	const appID = "app-piercer-test"
	const code = "fixture-auth-code"
	expiry := time.Now().Add(15 * time.Minute).UTC().Truncate(time.Second)
	token := "mas_v1." + strings.Repeat("a", 22) + "." + strings.Repeat("b", 43)
	var active atomic.Bool
	active.Store(true)
	var subject atomic.Value
	subject.Store("account-foreign")
	var challenge string
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity := map[string]any{"issuer": mid.Issuer, "subject": subject.Load().(string), "audience": origin + "/oauth-client", "appId": appID, "expiresAt": expiry}
		switch r.URL.Path {
		case "/v1/oauth/token":
			if r.Method != "POST" || r.ParseForm() != nil || r.PostForm.Get("code") != code {
				http.Error(w, "bad", 400)
				return
			}
			digest := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(digest[:]) != challenge {
				http.Error(w, "bad PKCE", 400)
				return
			}
			identity["access_token"] = token
			identity["token_type"] = "Bearer"
			identity["expires_in"] = 900
		case "/v1/oauth/application-session":
			if !active.Load() || r.Header.Get("Authorization") != "Bearer "+token {
				http.Error(w, "unauthorized", 401)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(identity)
	}))
	defer issuer.Close()
	app, err := mid.NewApplication(appID, origin, issuer.URL, base64.RawURLEncoding.EncodeToString(make([]byte, 32)), 1, func(s string) bool { return s == "account-owner" || s == "account-foreign" }, issuer.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := managementFixture(t)
	if owned {
		v, err := mid.NewVerifier(appID, origin+"/mcp", []byte("{\"keys\":[{\"kty\":\"OKP\",\"crv\":\"Ed25519\",\"use\":\"sig\",\"alg\":\"EdDSA\",\"kid\":\"fixture\",\"x\":\"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\"}]}"))
		if err != nil {
			t.Fatal(err)
		}
		reg, err := gateway.NewOwnedMIDRegistry(v)
		if err != nil {
			t.Fatal(err)
		}
		state := filepath.Join(t.TempDir(), "bindings.json")
		if err := os.WriteFile(state, []byte("{\"devices\":[{\"id\":\"win\",\"pin\":\"\",\"owner\":\"account-owner\"}],\"retired\":[]}"), 0600); err != nil {
			t.Fatal(err)
		}
		b, err = newLiveBindings(state, reg.Registry())
		if err != nil {
			t.Fatal(err)
		}
	}
	p := &pairHTTP{origin: origin, owner: "account-owner", owned: owned, slots: map[string]bool{"win": true}, bindings: b, app: app, sessions: map[string]pairSession{}, adminRate: rate.NewLimiter(100, 100), deviceRate: rate.NewLimiter(100, 100), disconnect: func(transport.Principal) {}}
	q, err := pairing.New(p.canPair)
	if err != nil {
		t.Fatal(err)
	}
	p.queue = q
	mux := http.NewServeMux()
	app.Register(mux)
	p.register(mux)
	ownerDir := t.TempDir()
	if err := os.Chmod(ownerDir, 0700); err != nil {
		t.Fatal(err)
	}
	instanceOwner, err := owner.New(ownerDir, origin, app)
	if err != nil {
		t.Fatal(err)
	}
	instanceOwner.Register(mux)

	req := pairing.Request{DeviceID: "win", Fingerprint: sha256.Sum256([]byte("synthetic MID request"))}
	ticket, err := q.Begin(req)
	if err != nil {
		t.Fatal(err)
	}
	path := "/pair/verify?code=" + url.QueryEscape(ticket.UserCode)
	request := func(method, path string, form url.Values, cookie *http.Cookie, basic bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if basic {
			r.SetBasicAuth("account-owner", "not-a-hosted-credential")
		}
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	bootstrap, err := os.ReadFile(filepath.Join(ownerDir, "owner-bootstrap"))
	if err != nil {
		t.Fatal(err)
	}
	ownerForm := url.Values{"bootstrap": {strings.TrimSpace(string(bootstrap))}, "password": {"fixture-owner-password"}, "confirm": {"fixture-owner-password"}}
	ownerSetup := request("POST", "/owner/setup", ownerForm, nil, false)
	if ownerSetup.Code != 303 {
		t.Fatal("owner setup", ownerSetup.Code)
	}
	var ownerCookie *http.Cookie
	for _, c := range ownerSetup.Result().Cookies() {
		if c.Name == owner.Cookie {
			ownerCookie = c
		}
	}
	if ownerCookie == nil {
		t.Fatal("owner cookie missing")
	}
	if w := request("GET", path, nil, ownerCookie, false); w.Code != 303 {
		t.Fatal("Owner cookie became MID management authority", w.Code)
	}
	if w := request("GET", "/owner/application", nil, ownerCookie, false); w.Code != 200 {
		t.Fatal("Owner management not independent of MID", w.Code)
	}
	if w := request("GET", path, nil, nil, true); w.Code != 403 {
		t.Fatal("hosted fallback", w.Code)
	}
	login := func(expect int) *http.Cookie {
		t.Helper()
		start := request("GET", path, nil, nil, false)
		if start.Code != 303 {
			t.Fatal("login redirect", start.Code)
		}
		loc, err := url.Parse(start.Header().Get("Location"))
		if err != nil || loc.Scheme+"://"+loc.Host != issuer.URL {
			t.Fatal("invalid MID origin")
		}
		challenge = loc.Query().Get("code_challenge")
		cookies := start.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("missing flow cookie")
		}
		w := request("GET", mid.CallbackPath+"?"+url.Values{"state": {loc.Query().Get("state")}, "code": {code}}.Encode(), nil, cookies[0], false)
		if w.Code != expect {
			t.Fatal("callback status", w.Code)
		}
		if expect != 303 {
			return nil
		}
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == managementCookie && cookie.Secure && cookie.HttpOnly {
				return cookie
			}
		}
		t.Fatal("management cookie missing")
		return nil
	}
	if owned {
		foreign := login(303)
		if w := request("GET", "/pair/verify", nil, foreign, false); w.Code != 200 || strings.Contains(w.Body.String(), ">win<") {
			t.Fatal("new account denied or foreign resource exposed", w.Code)
		}
		if w := request("GET", path, nil, foreign, false); w.Code != 404 {
			t.Fatal("foreign owner reviewed existing ID", w.Code)
		}
		newReq := pairing.Request{DeviceID: "new-device", Fingerprint: sha256.Sum256([]byte("new MID request"))}
		newTicket, err := q.Begin(newReq)
		if err != nil {
			t.Fatal(err)
		}
		newPath := "/pair/verify?code=" + url.QueryEscape(newTicket.UserCode)
		if w := request("GET", newPath, nil, foreign, false); w.Code != 200 {
			t.Fatal("new account cannot review new device", w.Code)
		}
		form := url.Values{"code": {newTicket.UserCode}, "id": {newReq.DeviceID}, "fingerprint": {hex.EncodeToString(newReq.Fingerprint[:])}}
		if w := request("POST", "/pair/approve", form, foreign, false); w.Code != 200 {
			t.Fatal("new account cannot approve new device", w.Code)
		}
		time.Sleep(2100 * time.Millisecond)
		approval, err := q.Claim(newTicket.PollSecret, newReq)
		if err != nil || approval.Subject != "account-foreign" || !p.validApproval(context.Background(), approval) {
			t.Fatal("new account approval invalid", err)
		}
		if _, exists := b.slot("new-device"); exists {
			t.Fatal("approval bound a device before issuance")
		}
	} else {
		login(403)
	}
	subject.Store("account-owner")
	cookie := login(303)
	if w := request("GET", "/owner/application", nil, cookie, false); w.Code != 303 {
		t.Fatal("MID cookie became Owner authority", w.Code)
	}
	w := request("GET", path, nil, cookie, false)
	fp := hex.EncodeToString(req.Fingerprint[:])
	if w.Code != 200 || !strings.Contains(w.Body.String(), fp) {
		t.Fatal("MID review", w.Code)
	}
	form := url.Values{"code": {ticket.UserCode}, "id": {"win"}, "fingerprint": {fp}}
	if w = request("POST", "/pair/approve", form, cookie, false); w.Code != 200 {
		t.Fatal("MID approval", w.Code)
	}
	time.Sleep(2100 * time.Millisecond)
	a, err := q.Claim(ticket.PollSecret, req)
	if err != nil || a.Reference == "" || !p.validApproval(context.Background(), a) {
		t.Fatal("MID reference invalid", err)
	}
	active.Store(false)
	if p.validApproval(context.Background(), a) {
		t.Fatal("revoked MID session remained authorized")
	}
	if w = request("POST", "/pair/revoke", form, cookie, false); w.Code != 403 {
		t.Fatal("revoked MID session allowed management", w.Code)
	}
	if slot, _ := b.slot("win"); *slot.Pin != "" {
		t.Fatal("auth fixture changed credential state")
	}
}

// Exercise the same durable owner/pin ledger used by account-owned MCP routing;
// synthetic fingerprints are never installed on a real device.
func TestAccountOwnedBindingLedger(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bindings.json")
	if err := os.WriteFile(path, []byte("{\"devices\":[],\"retired\":[]}"), 0600); err != nil {
		t.Fatal(err)
	}
	registry := func() *gateway.Registry {
		t.Helper()
		jwks := []byte("{\"keys\":[{\"kty\":\"OKP\",\"crv\":\"Ed25519\",\"use\":\"sig\",\"alg\":\"EdDSA\",\"kid\":\"fixture\",\"x\":\"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\"}]}")
		v, err := mid.NewVerifier("app-piercer-fixture", "https://piercer.example/mcp", jwks)
		if err != nil {
			t.Fatal(err)
		}
		r, err := gateway.NewOwnedMIDRegistry(v)
		if err != nil {
			t.Fatal(err)
		}
		return r.Registry()
	}
	b, err := newLiveBindings(path, registry())
	if err != nil {
		t.Fatal(err)
	}
	p := &pairHTTP{owned: true, bindings: b}
	a := fmt.Sprintf("%x", sha256.Sum256([]byte("owned-a")))
	bpin := fmt.Sprintf("%x", sha256.Sum256([]byte("owned-b")))
	replacement := fmt.Sprintf("%x", sha256.Sum256([]byte("replacement")))
	disconnect := func(transport.Principal) {}
	if !p.canPair("account-a", "new-a") || !p.canPair("account-b", "new-b") {
		t.Fatal("new ID denied")
	}
	if err := b.change("new-a", "account-a", "", a, disconnect); err != nil {
		t.Fatal(err)
	}
	if err := b.change("new-b", "account-b", "", bpin, disconnect); err != nil {
		t.Fatal(err)
	}
	if p.canPair("account-b", "new-a") || p.canPair("account-a", "new-a") {
		t.Fatal("active ID accepted for re-pair")
	}
	if err := b.change("new-a", "account-b", a, "", disconnect); err == nil {
		t.Fatal("foreign revocation")
	}
	if got := p.managementPage("account-a").Devices; len(got) != 1 || got[0].ID != "new-a" {
		t.Fatalf("foreign resource visible: %v", got)
	}
	if got := p.managementPage("unknown-account").Devices; len(got) != 0 {
		t.Fatal("empty account leaked devices")
	}
	if err := b.change("new-a", "account-a", a, "", disconnect); err != nil {
		t.Fatal(err)
	}
	restarted, err := newLiveBindings(path, registry())
	if err != nil {
		t.Fatal(err)
	}
	p.bindings = restarted
	if p.canPair("account-b", "new-a") || !p.canPair("account-a", "new-a") {
		t.Fatal("retired ownership lost after restart")
	}
	if err := restarted.change("new-a", "account-a", "", a, disconnect); err == nil {
		t.Fatal("retired credential revived")
	}
	if err := restarted.change("new-a", "account-a", "", replacement, disconnect); err != nil {
		t.Fatal(err)
	}
	if err := restarted.change("third", "account-b", "", replacement, disconnect); err == nil {
		t.Fatal("credential reused across IDs")
	}
	if got := p.managementPage("account-b").Devices; len(got) != 1 || got[0].ID != "new-b" {
		t.Fatalf("foreign resource visible after restart: %v", got)
	}
}
