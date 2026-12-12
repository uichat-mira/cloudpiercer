package mid

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestApplicationRegistrationAndPKCE(t *testing.T) {
	const appID = "app-piercer-test"
	const origin = "https://piercer.example"
	const code = "isolated-authorization-code"
	secret := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	expiry := time.Now().Add(15 * time.Minute).UTC().Truncate(time.Second)
	var challenge string
	var exchanges atomic.Int32
	identity := map[string]any{"issuer": Issuer, "subject": "account-a", "audience": origin + "/oauth-client", "appId": appID, "expiresAt": expiry}
	token := "mas_v1." + strings.Repeat("a", 22) + "." + strings.Repeat("b", 43)
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/oauth/token":
			exchanges.Add(1)
			if r.Method != "POST" || r.ParseForm() != nil || len(r.PostForm) != 5 || r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("client_id") != origin+"/oauth-client" || r.PostForm.Get("redirect_uri") != origin+CallbackPath || r.PostForm.Get("code") != code {
				t.Error("invalid token exchange")
				http.Error(w, "bad", 400)
				return
			}
			h := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(h[:]) != challenge {
				t.Error("bad PKCE")
				http.Error(w, "bad", 400)
				return
			}
			out := map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 900}
			for k, v := range identity {
				out[k] = v
			}
			jsonReply(w, out, 200)
		case "/v1/oauth/application-session":
			if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("invalid session query")
				http.Error(w, "bad", 401)
				return
			}
			jsonReply(w, identity, 200)
		default:
			t.Error("unexpected issuer endpoint")
			http.NotFound(w, r)
		}
	}))
	defer issuer.Close()
	app, err := NewApplication(appID, origin, issuer.URL, secret, 1, func(s string) bool { return s == "account-a" })
	if err != nil {
		t.Fatal(err)
	}
	app.http = issuer.Client()
	request := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/", "/?utm_source=chatgpt.com", "/?", "/?utm_source=chatgpt.com&next=https%3A%2F%2Fother.example"} {
		w := request("GET", path, "", nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "/brand/cloudpiercer/theme.css") || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "other.example") {
			t.Fatalf("landing link failed: %s status=%d", path, w.Code)
		}
	}
	for _, path := range []string{ManifestPath, ProofPath, StartPath} {
		if w := request("GET", path+"?utm_source=chatgpt.com", "", nil); w.Code != 404 {
			t.Fatalf("protocol query restriction changed: %s status=%d", path, w.Code)
		}
	}
	manifest := request("GET", ManifestPath, "", nil)
	if manifest.Code != 200 || strings.Contains(manifest.Body.String(), secret) {
		t.Fatal("manifest invalid or leaked secret")
	}
	var m map[string]any
	if json.Unmarshal(manifest.Body.Bytes(), &m) != nil || m["appId"] != appID || m["iconUrl"] != origin+"/brand/cloudpiercer/icon-v1.png" {
		t.Fatal("invalid manifest")
	}
	proof := func(id, secret string) int {
		b, _ := json.Marshal(map[string]string{"appId": id, "appSecret": secret})
		return request("POST", ProofPath, string(b), nil).Code
	}
	if proof(appID, secret) != 200 || proof(appID, "wrong") != 403 || proof("foreign", secret) != 403 {
		t.Fatal("proof boundary")
	}
	start := request("GET", StartPath, "", nil)
	if start.Code != 303 {
		t.Fatalf("start %d", start.Code)
	}
	loc, err := url.Parse(start.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if loc.Scheme+"://"+loc.Host != issuer.URL || loc.Path != "/v1/oauth/authorize" || loc.Query().Get("client_id") != origin+"/oauth-client" || loc.Query().Get("code_challenge_method") != "S256" || loc.Query().Has("client_secret") {
		t.Fatal("authorization URL invalid")
	}
	state := loc.Query().Get("state")
	challenge = loc.Query().Get("code_challenge")
	cookies := start.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Value != state {
		t.Fatal("flow cookie invalid")
	}
	path := CallbackPath + "?" + url.Values{"state": {state}, "code": {code}}.Encode()
	if request("GET", path, "", nil).Code != 403 || exchanges.Load() != 0 {
		t.Fatal("unbound callback accepted")
	}
	w := request("GET", path, "", cookies[0])
	if w.Code != 200 || strings.Contains(w.Body.String(), token) || exchanges.Load() != 1 || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("verified callback failed: %d", w.Code)
	}
	if request("GET", path, "", cookies[0]).Code != 403 || exchanges.Load() != 1 {
		t.Fatal("callback replay accepted")
	}
	t.Log("public manifest, registration proof, PKCE, state/cookie binding, identity readback and one-use callback")
}
