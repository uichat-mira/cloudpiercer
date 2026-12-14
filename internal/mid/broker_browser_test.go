package mid

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBrokerBrowser(t *testing.T) {
	if os.Getenv("CLOUDPIERCER_PLAYWRIGHT_MODULE") == "" || os.Getenv("CLOUDPIERCER_CHROME") == "" {
		t.Skip("browser opt-in")
	}
	mux := http.NewServeMux()
	public := httptest.NewUnstartedServer(http.NewCrossOriginProtection().Handler(mux))
	origin := "https://" + public.Listener.Addr().String()
	defer public.Close()
	const appID = "app-browser-fixture"
	const code = "fixture-auth-code"
	token := "mas_v1." + strings.Repeat("a", 22) + "." + strings.Repeat("b", 43)
	identity := map[string]any{"issuer": Issuer, "subject": "browser-account", "audience": origin + "/oauth-client", "appId": appID, "expiresAt": time.Now().Add(20 * time.Minute).UTC().Truncate(time.Second)}
	var mu sync.Mutex
	challenge := ""
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/oauth/authorize":
			q := r.URL.Query()
			if q.Get("redirect_uri") != origin+CallbackPath {
				http.Error(w, "fixture invalid redirect", 400)
				return
			}
			mu.Lock()
			challenge = q.Get("code_challenge")
			mu.Unlock()
			http.Redirect(w, r, origin+CallbackPath+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), 303)
		case "/v1/oauth/token":
			_ = r.ParseForm()
			h := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			mu.Lock()
			expected := challenge
			mu.Unlock()
			if r.PostForm.Get("code") != code || base64.RawURLEncoding.EncodeToString(h[:]) != expected {
				http.Error(w, "fixture PKCE", 400)
				return
			}
			out := map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 1200}
			for k, v := range identity {
				out[k] = v
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/v1/oauth/application-session":
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(401)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "OAUTH_REAUTH_REQUIRED"}})
				return
			}
			_ = json.NewEncoder(w).Encode(identity)
		case "/v1/oauth/application-session/services":
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(401)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "OAUTH_REAUTH_REQUIRED"}})
				return
			}
			jsonReply(w, map[string]any{"services": []any{map[string]any{"appId": appID, "serviceId": ServiceID, "resource": origin + "/mcp", "scopes": []string{Scope}, "revision": 1, "manifestRevision": 1}}}, 200)
		default:
			http.NotFound(w, r)
		}
	}))
	defer issuer.Close()
	rt := issuer.Client().Transport.(*http.Transport).Clone()
	rt.TLSClientConfig.ServerName = "example.com" // httptest certificate DNS name; fixture only.
	app, err := NewApplication(appID, origin, strings.Replace(issuer.URL, "127.0.0.1", "localhost", 1), base64.RawURLEncoding.EncodeToString(make([]byte, 32)), 1, func(s string) bool { return s == "browser-account" }, rt)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewBroker(app, DelegationPolicy{
		Devices: func(string) []string { return []string{"fixture-device", "fixture-other"} },
		Handler: func(_ string, devices []string) http.Handler {
			if len(devices) != 1 || devices[0] != "fixture-device" {
				t.Error("OAuth consent widened selected device scope")
				return nil
			}
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	app.Register(mux)
	b.Register(mux)
	final := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Referer() != "" {
			http.Error(w, "unexpected final method or referrer", 400)
			return
		}
		q := r.URL.Query()
		if q.Get("error") == "access_denied" && !q.Has("code") {
			w.Write([]byte("FIXTURE_DENIAL_OK"))
			return
		}
		if q.Get("code") == "" || q.Has("error") {
			http.Error(w, "invalid callback", 400)
			return
		}
		w.Write([]byte("FIXTURE_CALLBACK_OK"))
	}))
	defer final.Close()
	finalURL := final.URL + "/apps-manage/oauth"
	callback := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Referer() != "" {
			http.Error(w, "unexpected method or referrer", 400)
			return
		}
		http.Redirect(w, r, finalURL+"?"+r.URL.RawQuery, http.StatusFound)
	}))
	defer callback.Close()
	public.StartTLS()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../scripts/oauth-browser.cjs", origin, strings.Replace(callback.URL, "127.0.0.1", "localhost", 1)+"/client-callback", finalURL)
	log, err := cmd.CombinedOutput()
	t.Logf("%s", log)
	if err != nil {
		t.Fatal(err)
	}
}
