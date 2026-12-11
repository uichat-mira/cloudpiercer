package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/pairing"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
	"golang.org/x/time/rate"
)

type pairConfig struct {
	Owner          string   `json:"owner"`
	Slots          []string `json:"slots"`
	AdminTokenFile string   `json:"admin_token_file"`
	IssuerCert     string   `json:"issuer_cert"`
	IssuerKey      string   `json:"issuer_key"`
}

type deviceIssuer struct {
	parent *x509.Certificate
	signer crypto.Signer
	roots  *x509.CertPool
}

func loadDeviceIssuer(certFile, keyFile string, roots *x509.CertPool) (*deviceIssuer, error) {
	der, err := readPEM(certFile, "CERTIFICATE")
	if err != nil {
		return nil, err
	}
	parent, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	// Never accept the offline root, an unconstrained CA, or an issuer
	// capable of issuing server-authentication certificates.
	if !parent.IsCA || !parent.BasicConstraintsValid || !parent.MaxPathLenZero || parent.KeyUsage&x509.KeyUsageCertSign == 0 || len(parent.ExtKeyUsage) != 1 || parent.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(parent.UnknownExtKeyUsage) != 0 {
		return nil, errors.New("dedicated clientAuth-only pathLen=0 device intermediate required")
	}
	chains, err := parent.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	if err != nil || len(chains) == 0 {
		return nil, errors.New("device issuer is not trusted by transport")
	}
	for _, chain := range chains {
		if len(chain) != 2 || bytes.Equal(parent.Raw, chain[len(chain)-1].Raw) {
			return nil, errors.New("issuer must be a direct subordinate of the offline transport root")
		}
	}
	raw, err := readPEM(keyFile, "PRIVATE KEY")
	if err != nil {
		return nil, err
	}
	key, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return nil, err
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, errors.New("invalid dedicated issuer key")
	}
	a, err := x509.MarshalPKIXPublicKey(signer.Public())
	b, e := x509.MarshalPKIXPublicKey(parent.PublicKey)
	if err != nil || e != nil || !bytes.Equal(a, b) {
		return nil, errors.New("issuer key mismatch")
	}
	return &deviceIssuer{parent: parent, signer: signer, roots: roots}, nil
}

func checkedCSR(id string, der []byte) (*x509.CertificateRequest, pairing.Request, error) {
	bad := errors.New("invalid device request")
	if !pairID.MatchString(id) || len(der) == 0 || len(der) > 4096 {
		return nil, pairing.Request{}, bad
	}
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil || csr.CheckSignature() != nil || csr.Subject.CommonName != id {
		return nil, pairing.Request{}, bad
	}
	p, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || p.Curve != elliptic.P256() || len(csr.Extensions) != 0 {
		return nil, pairing.Request{}, bad
	}
	return csr, pairing.Request{DeviceID: id, Fingerprint: sha256.Sum256(der)}, nil
}

func (i *deviceIssuer) issue(csr *x509.CertificateRequest, id string) ([]byte, string, error) {
	der, err := issueDeviceLeaf(i.parent, i.signer, csr, id, 30*24*time.Hour)
	if err != nil {
		return nil, "", err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, "", err
	}
	intermediates := x509.NewCertPool()
	intermediates.AddCert(i.parent)
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: i.roots, Intermediates: intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return nil, "", err
	}
	cert := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: i.parent.Raw})...)
	pin := sha256.Sum256(der)
	return cert, hex.EncodeToString(pin[:]), nil
}

type pairHTTP struct {
	origin     string
	owner      string
	admin      [32]byte
	slots      map[string]bool
	queue      *pairing.Queue
	bindings   *liveBindings
	issuer     *deviceIssuer
	ca         []byte
	disconnect func(transport.Principal)
	adminRate  *rate.Limiter
	deviceRate *rate.Limiter
	app        *mid.Application
	sessionMu  sync.Mutex
	sessions   map[string]pairSession
}

func newPairHTTP(path, origin, caFile string, tlsConfig *tls.Config, b *liveBindings, disconnect func(transport.Principal), app *mid.Application) (*pairHTTP, error) {
	raw, err := mid.ReadConfigFile(path)
	if err != nil {
		return nil, err
	}
	var c pairConfig
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return nil, err
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid pairing config")
	}
	if len(c.Slots) == 0 || len(c.Slots) > 256 || c.Owner == "" {
		return nil, errors.New("explicit pairing owner and slots required")
	}
	for _, path := range []string{c.IssuerCert, c.IssuerKey} {
		if !filepath.IsAbs(path) {
			return nil, errors.New("absolute issuer configuration paths required")
		}
	}
	var adminHash [32]byte
	if app == nil {
		if !pairID.MatchString(c.Owner) || !filepath.IsAbs(c.AdminTokenFile) {
			return nil, errors.New("standalone management identity required")
		}
		token, err := readToken(c.AdminTokenFile)
		if err != nil {
			return nil, err
		}
		if b.registry.IsConsumerToken(token) {
			return nil, errors.New("management credential must differ from every MCP consumer")
		}
		adminHash = sha256.Sum256([]byte(token))
	} else if c.AdminTokenFile != "" || !app.AllowsAccount(c.Owner) {
		return nil, errors.New("MID pairing requires an explicit allowed MID account and excludes standalone management credentials")
	}

	issuer, err := loadDeviceIssuer(c.IssuerCert, c.IssuerKey, tlsConfig.ClientCAs)
	if err != nil {
		return nil, err
	}
	ca, err := mid.ReadConfigFile(caFile)
	if err != nil {
		return nil, err
	}
	p := &pairHTTP{origin: origin, owner: c.Owner, admin: adminHash, slots: map[string]bool{}, bindings: b, issuer: issuer, ca: ca, disconnect: disconnect, adminRate: rate.NewLimiter(2, 10), deviceRate: rate.NewLimiter(20, 40), app: app, sessions: map[string]pairSession{}}
	for _, id := range c.Slots {
		slot, ok := b.slot(id)
		if !ok || p.slots[id] || (slot.Owner != "" && slot.Owner != c.Owner) || (*slot.Pin != "" && slot.Owner != c.Owner) {
			return nil, errors.New("pairing slot missing, duplicated or already bound outside this owner")
		}
		p.slots[id] = true
	}
	p.queue, err = pairing.New(func(subject, id string) bool {
		return subject == p.owner && p.slots[id]
	})
	return p, err
}

func (p *pairHTTP) register(mux *http.ServeMux) {
	for _, path := range []string{"/pair/start", "/pair/poll", "/pair/verify", "/pair/approve", "/pair/revoke"} {
		mux.Handle(path, p)
	}
}

type pairWireRequest struct {
	DeviceID   string `json:"device_id"`
	CSR        []byte `json:"csr"`
	PollSecret string `json:"poll_secret,omitempty"`
}
type pairStartResponse struct {
	UserCode        string `json:"user_code"`
	PollSecret      string `json:"poll_secret"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}
type pairPollResponse struct {
	Status      string `json:"status"`
	Certificate []byte `json:"certificate,omitempty"`
	CA          []byte `json:"ca,omitempty"`
}

func pairJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (p *pairHTTP) authenticate(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !p.adminRate.Allow() {
		http.Error(w, "rate limited", 429)
		return "", false
	}
	if p.app != nil {
		return p.authenticateMID(w, r)
	}
	name, password, ok := r.BasicAuth()
	hash := sha256.Sum256([]byte(password))
	if !ok || name != p.owner || subtle.ConstantTimeCompare(hash[:], p.admin[:]) != 1 {
		w.Header().Set("WWW-Authenticate", `Basic realm="Cloudpiercer device management", charset="UTF-8"`)
		http.Error(w, "management authentication required", 401)
		return "", false
	}
	return "", true
}

var reviewTemplate = template.Must(template.New("pair").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><title>Cloudpiercer pairing</title><h1>Cloudpiercer device pairing</h1><form method="get" action="/pair/verify"><label>Device code <input name="code" value="{{.Code}}" required></label><button>Review</button></form>{{if .Device}}<h2>Confirm this device</h2><p>Device slot: {{.Device}}</p><p>Compare this fingerprint with the device: <code>{{.Fingerprint}}</code></p><form method="post" action="/pair/approve"><input type="hidden" name="code" value="{{.Code}}"><input type="hidden" name="id" value="{{.Device}}"><input type="hidden" name="fingerprint" value="{{.Fingerprint}}"><button>Approve pairing</button></form>{{end}}<h2>Revoke a device</h2>{{range .Slots}}<form method="post" action="/pair/revoke"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="fingerprint" value="{{.Pin}}"><button>Revoke {{.ID}}</button></form>{{end}}</html>`))

func (p *pairHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	if r.URL.Path == "/pair/start" || r.URL.Path == "/pair/poll" {
		if r.Method != "POST" || r.URL.RawQuery != "" || r.Header.Get("Origin") != "" || strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]) != "application/json" {
			http.Error(w, "invalid device request", 400)
			return
		}
		if !p.deviceRate.Allow() {
			pairJSON(w, 429, pairPollResponse{Status: "slow_down"})
			return
		}
		var wire pairWireRequest
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		d.DisallowUnknownFields()
		if d.Decode(&wire) != nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid device request", 400)
			return
		}
		csr, req, err := checkedCSR(wire.DeviceID, wire.CSR)
		if err != nil || !p.slots[wire.DeviceID] {
			http.Error(w, "pairing unavailable", 400)
			return
		}
		slot, ok := p.bindings.slot(wire.DeviceID)
		if !ok || *slot.Pin != "" || (slot.Owner != "" && slot.Owner != p.owner) {
			http.Error(w, "pairing unavailable", 409)
			return
		}
		if r.URL.Path == "/pair/start" {
			if wire.PollSecret != "" {
				http.Error(w, "invalid device request", 400)
				return
			}
			t, err := p.queue.Begin(req)
			if err != nil {
				http.Error(w, "pairing unavailable", 429)
				return
			}
			pairJSON(w, 200, pairStartResponse{t.UserCode, t.PollSecret, p.origin + "/pair/verify", int(time.Until(t.ExpiresAt).Seconds()), 2})
			return
		}
		a, err := p.queue.ClaimFor(wire.PollSecret, req)
		switch {
		case errors.Is(err, pairing.ErrPending):
			pairJSON(w, 200, pairPollResponse{Status: "pending"})
			return
		case errors.Is(err, pairing.ErrSlowDown):
			pairJSON(w, 429, pairPollResponse{Status: "slow_down"})
			return
		case err != nil:
			http.Error(w, "pairing unavailable", 404)
			return
		}
		if !p.validApproval(r.Context(), a) {
			http.Error(w, "management authorization expired", 403)
			return
		}
		cert, pin, err := p.issuer.issue(csr, a.DeviceID)
		if err != nil {
			http.Error(w, "device issuance failed", 503)
			return
		}
		// Check the live MID session again at the durable commit boundary.
		if p.app != nil && !p.validApproval(r.Context(), a) {
			http.Error(w, "management authorization expired", 403)
			return
		}
		if err = p.bindings.change(a.DeviceID, a.Subject, "", pin, p.disconnect); err != nil {
			http.Error(w, "device binding failed; contact administrator", 409)
			return
		}
		pairJSON(w, 200, pairPollResponse{Status: "approved", Certificate: cert, CA: p.ca})
		return
	}
	reference, authenticated := p.authenticate(w, r)
	if !authenticated {
		return
	}
	if r.URL.Path == "/pair/verify" && r.Method == "GET" {
		data := struct {
			Code, Device, Fingerprint string
			Slots                     []pinEntry
		}{Code: r.URL.Query().Get("code")}
		for id := range p.slots {
			if slot, ok := p.bindings.slot(id); ok && slot.Owner == p.owner && *slot.Pin != "" {
				data.Slots = append(data.Slots, slot)
			}
		}
		if data.Code != "" {
			req, err := p.queue.Review(p.owner, data.Code)
			if err != nil {
				http.Error(w, "pairing unavailable", 404)
				return
			}
			data.Device = req.DeviceID
			data.Fingerprint = hex.EncodeToString(req.Fingerprint[:])
		}
		// A no-referrer policy serializes Origin as null on native HTML POST
		// navigation. Keep referrers same-origin only so legitimate forms
		// carry the exact Origin required by the management CSRF gate.
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = reviewTemplate.Execute(w, data)
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" || r.Header.Get("Origin") != p.origin {
		http.Error(w, "invalid management request", 403)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid management request", 400)
		return
	}
	id := r.PostForm.Get("id")
	fp := r.PostForm.Get("fingerprint")
	if !p.slots[id] {
		http.Error(w, "not authorized", 403)
		return
	}
	switch r.URL.Path {
	case "/pair/approve":
		pin, err := parsePin(fp)
		if err != nil || p.queue.ApproveWithReference(p.owner, r.PostForm.Get("code"), pairing.Request{DeviceID: id, Fingerprint: pin}, reference) != nil {
			http.Error(w, "pairing unavailable", 409)
			return
		}
	case "/pair/revoke":
		if _, err := parsePin(fp); err != nil {
			http.Error(w, "invalid credential", 400)
			return
		}
		if err := p.bindings.change(id, p.owner, fp, "", p.disconnect); err != nil {
			http.Error(w, "revocation rejected", 409)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("Confirmed. You may return to the device."))
}

const managementCookie = "__Host-cloudpiercer-pair"

type pairSession struct {
	login   mid.Login
	expires time.Time
}

func (p *pairHTTP) session(reference string) (mid.Login, bool) {
	p.sessionMu.Lock()
	defer p.sessionMu.Unlock()
	now := time.Now()
	for key, s := range p.sessions {
		if !s.expires.After(now) {
			delete(p.sessions, key)
		}
	}
	s, ok := p.sessions[reference]
	return s.login, ok
}
func (p *pairHTTP) validApproval(ctx context.Context, a pairing.Approval) bool {
	if a.Subject != p.owner || !p.slots[a.DeviceID] {
		return false
	}
	if p.app == nil {
		return a.Reference == ""
	}
	login, ok := p.session(a.Reference)
	return ok && login.Subject == a.Subject && p.app.RevalidateManagementLogin(ctx, login)
}
func (p *pairHTTP) authenticateMID(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.Header.Get("Authorization") != "" {
		http.Error(w, "MID browser session required", 403)
		return "", false
	}
	cookies := r.CookiesNamed(managementCookie)
	if len(cookies) == 1 && len(cookies[0].Value) <= 128 {
		digest := sha256.Sum256([]byte(cookies[0].Value))
		ref := hex.EncodeToString(digest[:])
		if login, ok := p.session(ref); ok && login.Subject == p.owner && p.app.RevalidateManagementLogin(r.Context(), login) {
			return ref, true
		}
	}
	if r.Method != "GET" || r.URL.Path != "/pair/verify" {
		http.Error(w, "MID management session required", 403)
		return "", false
	}
	code := r.URL.Query().Get("code")
	if len(code) > 32 {
		http.Error(w, "invalid pairing code", 400)
		return "", false
	}
	p.app.BeginManagementLogin(w, r, func(w http.ResponseWriter, r *http.Request, login mid.Login) {
		if login.Subject != p.owner {
			http.Error(w, "device management not authorized", 403)
			return
		}
		value := rand.Text()
		hash := sha256.Sum256([]byte(value))
		ref := hex.EncodeToString(hash[:])
		now := time.Now()
		expires := now.Add(5 * time.Minute)
		if login.ExpiresAt.Before(expires) {
			expires = login.ExpiresAt
		}
		p.sessionMu.Lock()
		for k, s := range p.sessions {
			if !s.expires.After(now) {
				delete(p.sessions, k)
			}
		}
		if len(p.sessions) >= 64 {
			p.sessionMu.Unlock()
			http.Error(w, "management session capacity reached", 503)
			return
		}
		p.sessions[ref] = pairSession{login: login, expires: expires}
		p.sessionMu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: managementCookie, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: expires})
		target := "/pair/verify"
		if code != "" {
			target += "?" + url.Values{"code": {code}}.Encode()
		}
		http.Redirect(w, r, target, 303)
	})
	return "", false
}
