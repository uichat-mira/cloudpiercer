package mid

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestConsentProofRequiresVerifiedView(t *testing.T) {
	const origin = "https://piercer.example"
	b, err := NewBroker(&Application{origin: origin}, DelegationPolicy{
		Devices: func(string) []string { return nil },
		Handler: func(string, []string) http.Handler { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	flowID, cookie := randomValue(), randomValue()
	b.pending[flowID] = consent{cookieNonce: cookie, request: authorization{client: &client{name: "fixture"}, redirect: "https://client.example/callback", state: "original-state"}, login: Login{Subject: "owner", ExpiresAt: time.Now().Add(time.Hour)}, expires: time.Now().Add(time.Minute)}
	view := func(cookieValue string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", origin+consentPath+"?flow="+flowID, nil)
		if cookieValue != "" {
			r.AddCookie(&http.Cookie{Name: consentCookiePrefix + flowID, Value: cookieValue})
		}
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		return w
	}
	submit := func(proof, from, cookieValue string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", origin+consentPath, strings.NewReader(url.Values{"flow": {flowID}, "proof": {proof}, "decision": {"deny"}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if from != "" {
			r.Header.Set("Origin", from)
		}
		if cookieValue != "" {
			r.AddCookie(&http.Cookie{Name: consentCookiePrefix + flowID, Value: cookieValue})
		}
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		return w
	}
	if w := submit(cookie, origin, cookie); w.Code != 403 || !strings.Contains(w.Body.String(), "consent_proof_invalid") {
		t.Fatal("unrendered consent accepted")
	}
	for _, v := range []string{"", randomValue()} {
		if w := view(v); w.Code != 403 {
			t.Fatal("unverified view accepted")
		}
		if b.pending[flowID].formProof != ([32]byte{}) {
			t.Fatal("unverified view issued proof")
		}
	}
	w := view(cookie)
	if w.Code != 200 || strings.Contains(w.Body.String(), cookie) {
		t.Fatal("invalid rendered form or cookie disclosure")
	}
	m := regexp.MustCompile("name=\"proof\" value=\"([A-Za-z0-9_-]{43})\"").FindStringSubmatch(w.Body.String())
	if len(m) != 2 || m[1] == cookie {
		t.Fatal("independent form proof missing")
	}
	proof := m[1]
	for _, tc := range []struct{ proof, origin, cookie string }{
		{proof, "", cookie}, {proof, "https://foreign.example", ""}, {proof, origin, randomValue()}, {randomValue(), origin, ""}, {cookie, origin, cookie},
	} {
		if w := submit(tc.proof, tc.origin, tc.cookie); w.Code != 403 {
			t.Fatal("invalid proof or origin accepted")
		}
	}
	if w := submit(proof, origin, ""); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Refresh"), "0; url=https://client.example/callback?") || !strings.Contains(w.Header().Get("Refresh"), "error=access_denied") || w.Header().Get("Location") != "" {
		t.Fatal("verified form did not preserve explicit deny")
	}
	if w := submit(proof, origin, ""); w.Code != 403 {
		t.Fatal("consent proof replay accepted")
	}
}
