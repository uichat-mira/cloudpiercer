// Package mid consumes the instance-scoped Mira ID service credential.
// It does not issue tokens, enroll accounts or implement an OAuth server.
package mid

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const Issuer = "mira:cloud-auth"
const Scope = "cloudpiercer.access"
const ServiceID = "cloudpiercer"

var ErrInvalid = errors.New("invalid MID service credential")
var appIDPattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._:-]{7,159}$")
var kidPattern = regexp.MustCompile("^[A-Za-z0-9._-]{1,64}$")

type Principal struct {
	AccountID, DeviceID string
	ExpiresAt           time.Time
}
type Verifier struct {
	appID, resource string
	keys            map[string]ed25519.PublicKey
}

// NewVerifier accepts an operator-trusted JWKS snapshot. Rotation is an
// explicit configuration operation, not discovery from untrusted JWT headers.
func NewVerifier(appID, resource string, jwks []byte) (*Verifier, error) {
	u, err := url.Parse(resource)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "/mcp" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || !appIDPattern.MatchString(appID) {
		return nil, errors.New("invalid MID instance/resource")
	}
	var set struct {
		Keys []struct{ Kty, Crv, Use, Alg, Kid, X string }
	}
	if len(jwks) > 1<<20 || json.Unmarshal(jwks, &set) != nil || len(set.Keys) == 0 || len(set.Keys) > 32 {
		return nil, errors.New("invalid trusted MID JWKS")
	}
	v := &Verifier{appID: appID, resource: resource, keys: map[string]ed25519.PublicKey{}}
	for _, key := range set.Keys {
		x, err := base64.RawURLEncoding.Strict().DecodeString(key.X)
		if err != nil || len(x) != ed25519.PublicKeySize || key.Kty != "OKP" || key.Crv != "Ed25519" || key.Use != "sig" || key.Alg != "EdDSA" || !kidPattern.MatchString(key.Kid) || v.keys[key.Kid] != nil {
			return nil, errors.New("invalid or duplicate MID signing key")
		}
		v.keys[key.Kid] = ed25519.PublicKey(x)
	}
	return v, nil
}
func ReadConfigFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, errors.New("configuration must be a regular bounded file")
	}
	return io.ReadAll(io.LimitReader(f, (1<<20)+1))
}

// Exact object keys prevent duplicate-key or case-insensitive alias ambiguity.
func exact(raw []byte, keys ...string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return nil, ErrInvalid
	}
	allowed := map[string]bool{}
	for _, k := range keys {
		allowed[k] = true
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		t, err := d.Token()
		k, ok := t.(string)
		if err != nil || !ok || !allowed[k] || fields[k] != nil {
			return nil, ErrInvalid
		}
		var r json.RawMessage
		if d.Decode(&r) != nil {
			return nil, ErrInvalid
		}
		fields[k] = r
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return nil, ErrInvalid
	}
	if _, err := d.Token(); err != io.EOF || len(fields) != len(keys) {
		return nil, ErrInvalid
	}
	return fields, nil
}
func (v *Verifier) Verify(token string, now time.Time) (Principal, error) {
	var p Principal
	if len(token) > 8192 {
		return p, ErrInvalid
	}
	segments := strings.Split(token, ".")
	if len(segments) != 3 {
		return p, ErrInvalid
	}
	decode := base64.RawURLEncoding.Strict().DecodeString
	header, err := decode(segments[0])
	if err != nil {
		return p, ErrInvalid
	}
	if _, err := exact(header, "alg", "typ", "kid"); err != nil {
		return p, ErrInvalid
	}
	var h struct{ Alg, Typ, Kid string }
	if json.Unmarshal(header, &h) != nil || h.Alg != "EdDSA" || h.Typ != "JWT" {
		return p, ErrInvalid
	}
	sig, err := decode(segments[2])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return p, ErrInvalid
	}
	key := v.keys[h.Kid]
	if key == nil || !ed25519.Verify(key, []byte(segments[0]+"."+segments[1]), sig) {
		return p, ErrInvalid
	}
	body, err := decode(segments[1])
	if err != nil {
		return p, ErrInvalid
	}
	if _, err := exact(body, "iss", "sub", "device_id", "aud", "app_id", "service_id", "resource", "scope", "iat", "nbf", "exp"); err != nil {
		return p, ErrInvalid
	}
	var c struct {
		Iss      string   `json:"iss"`
		Sub      string   `json:"sub"`
		Device   string   `json:"device_id"`
		Aud      string   `json:"aud"`
		App      string   `json:"app_id"`
		Service  string   `json:"service_id"`
		Resource string   `json:"resource"`
		Scope    []string `json:"scope"`
		Iat      *int64   `json:"iat"`
		Nbf      *int64   `json:"nbf"`
		Exp      *int64   `json:"exp"`
	}
	if json.Unmarshal(body, &c) != nil || c.Iss != Issuer || c.Aud != v.resource || c.Resource != v.resource || c.App != v.appID || c.Service != ServiceID || len(c.Scope) != 1 || c.Scope[0] != Scope || !identity(c.Sub) || !identity(c.Device) || c.Iat == nil || c.Nbf == nil || c.Exp == nil {
		return p, ErrInvalid
	}
	i, n, e := *c.Iat, *c.Nbf, *c.Exp
	if i < 0 || n < i || e <= n || i > now.Unix() || n > now.Unix() || e <= now.Unix() || e-i > 600 {
		return p, ErrInvalid
	}
	return Principal{AccountID: c.Sub, DeviceID: c.Device, ExpiresAt: time.Unix(e, 0)}, nil
}
func identity(s string) bool { return s != "" && len(s) <= 128 && strings.TrimSpace(s) == s }
