package mid

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"
)

func TestInstanceCredential(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	jwks, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{"kty": "OKP", "crv": "Ed25519", "use": "sig", "alg": "EdDSA", "kid": "test-key", "x": enc(pub)}}})
	const resource = "https://piercer.example/mcp"
	const app = "app-test-instance"
	v, err := NewVerifier(app, resource, jwks)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1790000000, 0)
	claims := map[string]any{"iss": Issuer, "sub": "account-a", "device_id": "terminal-a", "aud": resource, "app_id": app, "service_id": ServiceID, "resource": resource, "scope": []string{Scope}, "iat": now.Unix() - 1, "nbf": now.Unix() - 1, "exp": now.Unix() + 299}
	header := []byte(`{"alg":"EdDSA","typ":"JWT","kid":"test-key"}`)
	sign := func(h, b []byte) string {
		s := enc(h) + "." + enc(b)
		return s + "." + enc(ed25519.Sign(priv, []byte(s)))
	}
	body, _ := json.Marshal(claims)
	token := sign(header, body)
	p, err := v.Verify(token, now)
	if err != nil || p.AccountID != "account-a" || p.DeviceID != "terminal-a" {
		t.Fatalf("valid credential: %+v %v", p, err)
	}
	cases := []struct {
		key   string
		value any
	}{
		{"iss", "other"}, {"aud", "https://foreign.example/mcp"}, {"resource", "https://foreign.example/mcp"}, {"app_id", "other"}, {"service_id", "other"},
		{"scope", []string{}}, {"scope", []string{Scope, "extra"}}, {"sub", ""}, {"device_id", ""}, {"iat", now.Unix() + 1}, {"iat", nil},
		{"nbf", now.Unix() + 1}, {"exp", now.Unix()}, {"exp", now.Unix() + 601}, {"unknown", "value"},
	}
	for _, c := range cases {
		clone := map[string]any{}
		for k, x := range claims {
			clone[k] = x
		}
		clone[c.key] = c.value
		b, _ := json.Marshal(clone)
		if _, err := v.Verify(sign(header, b), now); err == nil {
			t.Errorf("accepted invalid %s: %v", c.key, c.value)
		}
	}
	for _, h := range []string{`{"alg":"none","typ":"JWT","kid":"test-key"}`, `{"alg":"EdDSA","typ":"JWT","kid":"unknown"}`, `{"alg":"EdDSA","typ":"JWT","kid":"test-key","jku":"https://foreign.example"}`} {
		if _, err := v.Verify(sign([]byte(h), body), now); err == nil {
			t.Error("accepted invalid header")
		}
	}
	dup := append(append([]byte{}, body[:len(body)-1]...), []byte(`,"sub":"other"}`)...)
	if _, err := v.Verify(sign(header, dup), now); err == nil {
		t.Fatal("accepted duplicate signed claim")
	}
	bad := []byte(token)
	bad[len(bad)-10] ^= 1
	if _, err := v.Verify(string(bad), now); err == nil {
		t.Fatal("accepted modified signature")
	}
	if _, err := v.Verify(token, now.Add(300*time.Second)); err == nil {
		t.Fatal("accepted expired credential")
	}
}
