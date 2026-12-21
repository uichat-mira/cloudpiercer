package main

import (
	"bytes"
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
	"io"

	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/pairing"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
	"github.com/uichat-mira/cloudpiercer/internal/webui"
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
	owned      bool
	admin      [32]byte
	slots      map[string]bool
	queue      *pairing.Queue
	bindings   *liveBindings
	issuer     *deviceIssuer
	ca         []byte
	disconnect func(transport.Principal)
	online     func(transport.Principal) bool
	adminRate  *rate.Limiter
	deviceRate *rate.Limiter
	app        *mid.Application
	broker     *mid.Broker
	ownerUI    bool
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
	owned := b.registry.AccountOwned()
	if owned {
		if app == nil || c.Owner != "" || len(c.Slots) != 0 || c.AdminTokenFile != "" {
			return nil, errors.New("account-owned pairing excludes static owner, slots and standalone credentials")
		}
	} else if len(c.Slots) == 0 || len(c.Slots) > 256 || c.Owner == "" {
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
	} else if !owned && (c.AdminTokenFile != "" || !app.AllowsAccount(c.Owner)) {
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
	p := &pairHTTP{origin: origin, owner: c.Owner, owned: owned, admin: adminHash, slots: map[string]bool{}, bindings: b, issuer: issuer, ca: ca, disconnect: disconnect, adminRate: rate.NewLimiter(2, 10), deviceRate: rate.NewLimiter(20, 40), app: app, sessions: map[string]pairSession{}}
	for _, id := range c.Slots {
		slot, ok := b.slot(id)
		if !ok || p.slots[id] || (slot.Owner != "" && slot.Owner != c.Owner) || (*slot.Pin != "" && slot.Owner != c.Owner) {
			return nil, errors.New("pairing slot missing, duplicated or already bound outside this owner")
		}
		p.slots[id] = true
	}
	p.queue, err = pairing.New(p.canPair)
	return p, err
}

func (p *pairHTTP) register(mux *http.ServeMux) {
	if p.app != nil && p.app.LocalAccounts() != nil {
		mux.Handle("/pair/password", p)
	}
	for _, path := range []string{"/pair/start", "/pair/poll", "/pair/verify", "/pair/authorizations", "/pair/connection", "/pair/settings", "/pair/approve", "/pair/rename", "/pair/revoke", "/pair/logout", "/pair/authorization/revoke", "/pair/pat/create", "/pair/pat/replace", "/pair/authorization/list"} {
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

// For an unclaimed ID the exact verified CSR and explicit short-code
// approval are required. Once recorded, only its original owner can re-pair.
func (p *pairHTTP) canPair(subject, id string) bool {
	if !p.owned {
		return subject == p.owner && p.slots[id]
	}
	if subject == "" || !pairID.MatchString(id) {
		return false
	}
	slot, exists := p.bindings.slot(id)
	return !exists || (slot.Owner == subject && slot.Pin != nil && *slot.Pin == "")
}

func (s pinEntry) view() webui.Device {
	return webui.Device{ID: s.ID, Name: s.displayName(), SystemName: strings.TrimSpace(s.Info.Hostname), OS: s.Info.OS, Arch: s.Info.Arch, State: "未配对"}
}
func (p *pairHTTP) managementPage(subject string) webui.Page {
	data := webui.Page{View: "manage", Title: "我的设备", Local: p.app != nil && p.app.LocalAccounts() != nil, Hosted: p.app != nil && p.app.LocalAccounts() == nil, Managed: true, OwnerEnabled: p.ownerUI, Endpoint: p.origin + "/mcp", Account: subject}
	if p.app != nil {
		data.AuthOrigin = p.app.AuthOrigin()
		data.SignedIn = true
		if p.broker != nil {
			data.DelegationEnabled = true
			data.PATEnabled = p.owned && p.broker.PATEnabled()
			data.OAuthConfig = mcpConfig(p.origin+"/mcp", "")
			for _, g := range p.broker.Authorizations(subject) {
				data.Authorizations = append(data.Authorizations, webui.Authorization{ID: g.ID, Client: g.Client, Callback: g.Callback, Kind: g.Kind, Status: g.Status, AbsoluteExpires: formatAuthorizationExpiry(g.AbsoluteExpiresAt), LastUsed: formatLastUsed(g.LastUsed), Devices: g.Devices, Expires: formatAuthorizationExpiry(g.ExpiresAt)})
			}
		}
	}
	var slots []pinEntry
	if p.owned {
		slots = p.bindings.ownedSlots(subject)
	} else {
		for id := range p.slots {
			slot, ok := p.bindings.slot(id)
			if ok && (slot.Owner == "" || slot.Owner == subject) {
				slots = append(slots, slot)
			}
		}
	}
	for _, slot := range slots {
		d := slot.view()
		if slot.Pin != nil && *slot.Pin != "" && slot.Owner == subject {
			d.Bound, d.Pin, d.State = true, *slot.Pin, "离线"
			data.HasBoundDevice = true
			if pin, err := parsePin(d.Pin); err == nil && p.online != nil && p.online(pin) {
				d.Online, d.State = true, "在线"
			}
		}
		data.Devices = append(data.Devices, d)
	}
	sort.Slice(data.Devices, func(i, j int) bool { return data.Devices[i].ID < data.Devices[j].ID })
	return data
}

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
		if err != nil || (!p.owned && !p.slots[wire.DeviceID]) {
			http.Error(w, "pairing unavailable", 400)
			return
		}
		slot, ok := p.bindings.slot(wire.DeviceID)
		if (ok && (slot.Pin == nil || *slot.Pin != "")) || (!p.owned && (!ok || (slot.Owner != "" && slot.Owner != p.owner))) {
			http.Error(w, "pairing unavailable", 409)
			return
		}
		if r.URL.Path == "/pair/start" {
			if wire.PollSecret != "" {
				http.Error(w, "invalid device request", 400)
				return
			}
			t, err := p.queue.BeginWithInfo(req, deviceinfo.Decode(r.Header.Get(deviceinfo.Header)))
			if err != nil {
				http.Error(w, "pairing unavailable", 429)
				return
			}
			pairJSON(w, 200, pairStartResponse{t.UserCode, t.PollSecret, p.origin + "/pair/verify", int(time.Until(t.ExpiresAt).Seconds()), 2})
			return
		}
		a, err := p.queue.Claim(wire.PollSecret, req)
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
		if !p.validApproval(a) {
			http.Error(w, "management authorization expired", 403)
			return
		}
		cert, pin, err := p.issuer.issue(csr, a.DeviceID)
		if err != nil {
			http.Error(w, "device issuance failed", 503)
			return
		}
		// Check the local management session at the durable commit boundary.
		if p.app != nil && !p.validApproval(a) {
			http.Error(w, "management authorization expired", 403)
			return
		}
		if err = p.bindings.changeWithProfile(a.DeviceID, a.Subject, "", pin, p.disconnect, deviceProfile{Info: a.Info, Name: a.Name}); err != nil {
			http.Error(w, "device binding failed; contact administrator", 409)
			return
		}

		pairJSON(w, 200, pairPollResponse{Status: "approved", Certificate: cert, CA: p.ca})
		return
	}
	// Local sign-out must remain possible even when MID has expired or
	// revoked the upstream session. It never grants resource authority.
	if r.URL.Path == "/pair/logout" {
		p.logout(w, r)
		return
	}
	reference, authenticated := p.authenticate(w, r)
	if !authenticated {
		return
	}
	subject := p.owner
	if p.owned {
		session, ok := p.session(reference)
		if !ok {
			http.Error(w, "management session required", 403)
			return
		}
		subject = session.subject
	}
	if r.URL.Path == "/pair/authorization/list" && r.Method == "GET" && r.URL.RawQuery == "" {
		if p.broker == nil || p.app == nil {
			http.NotFound(w, r)
			return
		}
		pairJSON(w, 200, p.broker.Authorizations(subject))
		return
	}
	if managementGET(r) {
		data := p.managementPage(subject)
		if p.app != nil {
			data.Account = p.managementAccount(r)
		}
		switch r.URL.Path {
		case "/pair/authorizations":
			if !data.DelegationEnabled {
				http.NotFound(w, r)
				return
			}
			data.Section, data.Title = "authorizations", "第三方授权"
		case "/pair/connection":
			data.Section, data.Title = "connection", "MCP 接入"
		case "/pair/settings":
			data.Section, data.Title = "settings", "设置"
			data.ServerRevision, data.ServerModified = buildIdentity()
		case "/pair/verify":
			data.Code = r.URL.Query().Get("code")
		}

		if data.Code != "" {
			data.Section, data.Title = "pairing", "配对设备"
			req, info, err := p.queue.ReviewWithInfo(subject, data.Code)
			if err != nil {
				data.Error = "配对码无效、已过期或不可用，请在设备上重新发起。"
				webui.Render(w, http.StatusNotFound, data)
				return
			}
			data.Device = req.DeviceID
			data.PairName = strings.TrimSpace(info.Hostname)
			data.PairPlatform = webui.Device{OS: info.OS, Arch: info.Arch}.Platform()
			data.Fingerprint = hex.EncodeToString(req.Fingerprint[:])
		}
		webui.Render(w, http.StatusOK, data)
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != p.origin {
		http.Error(w, "invalid management request", 403)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid management request", 400)
		return
	}
	if r.URL.Path == "/pair/password" {
		if p.app == nil || p.app.LocalAccounts() == nil || len(r.PostForm) != 2 || p.app.LocalAccounts().Password(subject, r.PostForm.Get("current"), r.PostForm.Get("password"), false) != nil {
			webui.Render(w, 403, webui.Page{Local: true, Title: "改密失败", Message: "请检查当前密码和新密码。", Back: "/pair/settings"})
			return
		}
		p.clearSession(w, r)
		return
	}
	if r.URL.Path == "/pair/pat/create" || r.URL.Path == "/pair/pat/replace" {
		p.issuePAT(w, r, subject)
		return
	}
	if r.URL.Path == "/pair/authorization/revoke" {
		if p.app == nil || p.broker == nil || len(r.PostForm) != 1 || len(r.PostForm["id"]) != 1 {
			http.Error(w, "invalid authorization request", 400)
			return
		}
		if err := p.broker.RevokeAuthorization(subject, r.PostForm.Get("id")); err != nil {
			if errors.Is(err, mid.ErrAuthorizationNotFound) {
				http.Error(w, "authorization not found", 404)
			} else {
				http.Error(w, "authorization storage unavailable", 503)
			}
			return
		}
		http.Redirect(w, r, "/pair/authorizations", 303)
		return
	}
	id := r.PostForm.Get("id")
	fp := r.PostForm.Get("fingerprint")
	if (!p.owned && !p.slots[id]) || !pairID.MatchString(id) {
		http.Error(w, "not authorized", 403)
		return
	}
	switch r.URL.Path {
	case "/pair/approve":
		pin, err := parsePin(fp)
		if err != nil || len(r.PostForm["name"]) > 1 || p.queue.ApproveNamed(subject, r.PostForm.Get("code"), pairing.Request{DeviceID: id, Fingerprint: pin}, reference, strings.TrimSpace(r.PostForm.Get("name"))) != nil {
			http.Error(w, "pairing unavailable", 409)
			return
		}
	case "/pair/rename":
		if len(r.PostForm) != 3 || len(r.PostForm["id"]) != 1 || len(r.PostForm["fingerprint"]) != 1 || len(r.PostForm["name"]) != 1 {
			http.Error(w, "invalid rename request", 400)
			return
		}
		if err := p.bindings.rename(id, subject, fp, r.PostForm.Get("name")); err != nil {
			data := p.managementPage(subject)
			if p.app != nil {
				data.Account = p.managementAccount(r)
			}
			data.RenameID = id
			data.RenameValue = r.PostForm.Get("name")
			data.RenameError = "保存失败，请核对设备状态后重试。"
			webui.Render(w, http.StatusConflict, data)
			return
		}
		http.Redirect(w, r, "/pair/verify", http.StatusSeeOther)
		return
	case "/pair/revoke":
		if _, err := parsePin(fp); err != nil {
			http.Error(w, "invalid credential", 400)
			return
		}
		if err := p.bindings.change(id, subject, fp, "", p.disconnect); err != nil {
			http.Error(w, "revocation rejected", 409)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	title, message := "配对已批准", "请返回设备等待领取凭据并建立连接。"
	if r.URL.Path == "/pair/revoke" {
		title, message = "设备已撤销", "原设备凭据已失效。再次连接需要重新配对。"
	}
	authOrigin := ""
	account := p.managementAccount(r)
	if p.app != nil {
		authOrigin = p.app.AuthOrigin()
	}
	webui.Render(w, http.StatusOK, webui.Page{Title: title, Message: message, Local: p.app != nil && p.app.LocalAccounts() != nil, Hosted: p.app != nil && p.app.LocalAccounts() == nil, Managed: true, OwnerEnabled: p.ownerUI, Account: account, SignedIn: account != "", AuthOrigin: authOrigin, Back: "/pair/verify"})
}

func (p *pairHTTP) logout(w http.ResponseWriter, r *http.Request) {
	if p.app == nil || r.Method != http.MethodPost || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Origin") != p.origin || r.Header.Get("Authorization") != "" {
		http.Error(w, "invalid logout", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil || len(r.PostForm) != 0 {
		http.Error(w, "invalid logout", http.StatusBadRequest)
		return
	}
	p.clearSession(w, r)
}
func (p *pairHTTP) clearSession(w http.ResponseWriter, r *http.Request) {
	if ref, _, ok := p.managementReference(r); ok {
		p.sessionMu.Lock()
		delete(p.sessions, ref)
		p.sessionMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: managementCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

const managementCookie = "__Host-cloudpiercer-pair"

type pairSession struct {
	version  string
	subject  string
	username string
	expires  time.Time
}

func (p *pairHTTP) session(reference string) (pairSession, bool) {
	p.sessionMu.Lock()
	defer p.sessionMu.Unlock()
	now := time.Now()
	for key, s := range p.sessions {
		if !s.expires.After(now) {
			delete(p.sessions, key)
		}
	}
	s, ok := p.sessions[reference]
	if ok && p.app != nil && !p.app.Current(s.subject, s.version) {
		delete(p.sessions, reference)
		return pairSession{}, false
	}
	return s, ok
}
func (p *pairHTTP) validApproval(a pairing.Approval) bool {
	if !p.canPair(a.Subject, a.DeviceID) {
		return false
	}
	if p.app == nil {
		return a.Reference == ""
	}
	session, ok := p.session(a.Reference)
	return ok && session.subject == a.Subject
}

// managementReference resolves a valid local browser session; login proof was
// checked when the session was created, not on every management operation.
func (p *pairHTTP) managementReference(r *http.Request) (string, pairSession, bool) {
	if r.Header.Get("Authorization") != "" {
		return "", pairSession{}, false
	}
	cookies := r.CookiesNamed(managementCookie)
	if len(cookies) != 1 || len(cookies[0].Value) > 128 {
		return "", pairSession{}, false
	}
	digest := sha256.Sum256([]byte(cookies[0].Value))
	ref := hex.EncodeToString(digest[:])
	session, ok := p.session(ref)
	return ref, session, ok && (p.owned || session.subject == p.owner)
}
func (p *pairHTTP) managementAccount(r *http.Request) string {
	_, session, ok := p.managementReference(r)
	if !ok {
		return ""
	}
	return session.username
}
func managementGET(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	switch r.URL.Path {
	case "/pair/verify":
		return true
	case "/pair/authorizations", "/pair/connection", "/pair/settings":
		return r.URL.RawQuery == "" && !r.URL.ForceQuery
	default:
		return false
	}
}

func (p *pairHTTP) authenticateMID(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.Header.Get("Authorization") != "" {
		http.Error(w, "browser session required", 403)
		return "", false
	}
	if ref, _, ok := p.managementReference(r); ok {
		return ref, true
	}
	if !managementGET(r) {
		webui.Render(w, http.StatusForbidden, webui.Page{Title: "登录已失效", Message: "请重新登录后再确认操作。本次操作未执行。", Local: p.app.LocalAccounts() != nil, Hosted: p.app.LocalAccounts() == nil, Managed: true, Back: "/pair/verify"})
		return "", false
	}
	code := r.URL.Query().Get("code")
	if len(code) > 32 {
		http.Error(w, "invalid pairing code", 400)
		return "", false
	}
	target := r.URL.Path
	if code != "" {
		target += "?" + url.Values{"code": {code}}.Encode()
	}
	p.app.BeginManagementLogin(w, r, func(w http.ResponseWriter, r *http.Request, login mid.Login) {
		if !p.owned && login.Subject != p.owner {
			http.Error(w, "device management not authorized", 403)
			return
		}
		username, err := p.app.ManagementProfile(r.Context(), login)
		if err != nil {
			webui.Render(w, http.StatusBadGateway, webui.Page{Title: "账户资料获取失败", Message: "未获取有效账户资料，请重新登录。", Local: p.app.LocalAccounts() != nil, Hosted: p.app.LocalAccounts() == nil, Managed: true, Back: "/pair/verify"})
			return
		}
		value := rand.Text()
		hash := sha256.Sum256([]byte(value))
		ref := hex.EncodeToString(hash[:])
		now := time.Now()
		// Preserve the existing bounded browser-session lifetime;
		// retain only the verified subject and display username locally.
		expires := login.ExpiresAt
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
		p.sessions[ref] = pairSession{version: login.LocalVersion, subject: login.Subject, username: username, expires: expires}
		p.sessionMu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: managementCookie, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: expires})
		http.Redirect(w, r, target, 303)
	})
	return "", false
}

func formatAuthorizationExpiry(t time.Time) string {
	if t.IsZero() {
		return "永久有效"
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

func formatLastUsed(t time.Time) string {
	if t.IsZero() {
		return "尚未使用"
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}
func (p *pairHTTP) issuePAT(w http.ResponseWriter, r *http.Request, subject string) {
	if p.app == nil || p.broker == nil || !p.owned {
		http.NotFound(w, r)
		return
	}
	var request mid.PATRequest
	if r.URL.Path == "/pair/pat/replace" {
		if len(r.PostForm) != 1 || len(r.PostForm["id"]) != 1 || r.PostForm.Get("id") == "" {
			http.Error(w, "invalid request", 400)
			return
		}
		request.ReplaceID = r.PostForm.Get("id")
	} else {
		if len(r.PostForm) != 3 || len(r.PostForm["name"]) != 1 || len(r.PostForm["days"]) != 1 || len(r.PostForm["scope"]) != 1 || r.PostForm.Get("scope") != "account" {
			http.Error(w, "invalid request", 400)
			return
		}
		days, err := strconv.Atoi(r.PostForm.Get("days"))
		if err != nil {
			http.Error(w, "invalid duration", 400)
			return
		}
		request = mid.PATRequest{Name: strings.TrimSpace(r.PostForm.Get("name")), Days: days}
	}
	account := p.managementAccount(r)
	fail := func(w http.ResponseWriter, err error) {
		status := 400
		if errors.Is(err, mid.ErrAuthorizationNotFound) {
			status = 404
		}
		if errors.Is(err, mid.ErrPATUnavailable) {
			status = 503
		}
		webui.Render(w, status, webui.Page{Title: "令牌未签发", Message: "授权未完成，请返回授权管理重新操作。", Local: p.app.LocalAccounts() != nil, Hosted: p.app.LocalAccounts() == nil, Managed: true, OwnerEnabled: p.ownerUI, Account: account, SignedIn: account != "", AuthOrigin: p.app.AuthOrigin(), Back: "/pair/authorizations"})
	}
	result, err := p.broker.IssuePAT(subject, request)
	if err != nil {
		fail(w, err)
		return
	}
	webui.Render(w, 200, webui.Page{View: "pat-result", Title: "个人访问令牌已签发", Local: p.app.LocalAccounts() != nil, Hosted: p.app.LocalAccounts() == nil, Managed: true, OwnerEnabled: p.ownerUI, Account: account, SignedIn: account != "", AuthOrigin: p.app.AuthOrigin(),
		PATConfig: mcpConfig(p.origin+"/mcp", result.Token), PATExpiry: formatAuthorizationExpiry(result.ExpiresAt)})
}

func mcpConfig(endpoint, token string) string {
	server := map[string]any{"url": endpoint}
	if token != "" {
		server["headers"] = map[string]string{"Authorization": "Bearer " + token}
	}
	raw, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"cloudpiercer": server}}, "", "  ")
	return string(raw)
}
