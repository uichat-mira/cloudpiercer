// Package owner owns only instance administration, never MCP or MID identity.
package owner

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localaccount"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
	"github.com/uichat-mira/cloudpiercer/internal/webui"
	"golang.org/x/time/rate"
)

const Cookie = "__Host-cloudpiercer-owner"
const sessionTTL = 8 * time.Hour

type credential struct {
	Salt []byte `json:"salt"`
	Hash []byte `json:"hash"`
}
type Controller struct {
	mu                          sync.Mutex
	origin, path, bootstrapPath string
	app                         *mid.Application
	cred                        *credential
	bootstrap                   [32]byte
	sessions                    map[[32]byte]time.Time
	limiter                     *rate.Limiter
}

func randomToken() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func readPrivate(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return nil, errors.New("invalid private Owner state file")
	}
	return os.ReadFile(path)
}

// New uses an operator-readable, generated-once initialization token in the
// private state directory. No default credentials or first-visitor claim.
func New(dir, origin string, app *mid.Application) (*Controller, error) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || secretfile.CheckPrivate(dir) != nil {
		return nil, errors.New("Owner requires a private state directory")
	}
	o := &Controller{origin: origin, path: filepath.Join(dir, "owner.json"), bootstrapPath: filepath.Join(dir, "owner-bootstrap"), app: app, sessions: map[[32]byte]time.Time{}, limiter: rate.NewLimiter(rate.Every(2*time.Second), 5)}
	raw, err := readPrivate(o.path)
	if err == nil {
		var c credential
		if json.Unmarshal(raw, &c) != nil || len(c.Hash) != 32 || len(c.Salt) != 32 {
			return nil, errors.New("invalid Owner credential state")
		}
		o.cred = &c
		return o, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	raw, err = readPrivate(o.bootstrapPath)
	if errors.Is(err, os.ErrNotExist) {
		token := randomToken()
		if err = secretfile.Write(o.bootstrapPath, []byte(token+"\n")); err != nil {
			return nil, err
		}
		raw = []byte(token)
	} else if err != nil {
		return nil, err
	}
	token := strings.TrimSpace(string(raw))
	b, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(b) != 32 {
		return nil, errors.New("invalid Owner initialization token")
	}
	o.bootstrap = sha256.Sum256([]byte(token))
	return o, nil
}

func (o *Controller) verify(p string) bool {
	return o.cred != nil && localaccount.ValidPassword(p) && subtle.ConstantTimeCompare(localaccount.Digest(p, o.cred.Salt), o.cred.Hash) == 1
}
func (o *Controller) save(p string) error {
	c := credential{Salt: make([]byte, 32)}
	if _, err := rand.Read(c.Salt); err != nil {
		return err
	}
	c.Hash = localaccount.Digest(p, c.Salt)
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err = secretfile.Write(o.path, raw); err != nil {
		return err
	}
	o.cred = &c
	clear(o.sessions)
	o.bootstrap = [32]byte{}
	// An initialized credential always takes precedence over the bootstrap.
	_ = os.Remove(o.bootstrapPath)
	return nil
}

func (o *Controller) session(r *http.Request) ([32]byte, bool) {
	c := r.CookiesNamed(Cookie)
	if len(c) != 1 || len(c[0].Value) != 43 {
		return [32]byte{}, false
	}
	h := sha256.Sum256([]byte(c[0].Value))
	exp, ok := o.sessions[h]
	return h, ok && exp.After(time.Now())
}
func (o *Controller) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: Cookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
}
func (o *Controller) issue(w http.ResponseWriter) bool {
	for h, exp := range o.sessions {
		if !exp.After(time.Now()) {
			delete(o.sessions, h)
		}
	}
	if len(o.sessions) >= 64 {
		return false
	}
	s := randomToken()
	o.sessions[sha256.Sum256([]byte(s))] = time.Now().Add(sessionTTL)
	http.SetCookie(w, &http.Cookie{Name: Cookie, Value: s, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: int(sessionTTL.Seconds())})
	return true
}

func (o *Controller) Register(mux *http.ServeMux) {
	if o.app != nil && o.app.LocalAccounts() != nil {
		for _, suffix := range []string{"", "/create", "/password", "/disable", "/enable", "/registration"} {
			mux.Handle("/owner/users"+suffix, o)
		}
	}
	for _, p := range []string{"/owner", "/owner/login", "/owner/setup", "/owner/password", "/owner/application", "/owner/application/reveal", "/owner/application/rotate", "/owner/logout"} {
		mux.Handle(p, o)
	}
}
func (o *Controller) page(w http.ResponseWriter, status int, view, notice, secret string) {
	p := webui.Page{View: view, Title: "实例管理", Hosted: o.app != nil, Managed: o.app != nil && o.app.ManagementUIEnabled(), OwnerEnabled: true, OwnerNotice: notice, OwnerSecret: secret}
	if o.app != nil && o.app.LocalAccounts() != nil {
		p.Local, p.Hosted = true, false
		if view == "owner-app" {
			p.Users, p.Registration = o.app.LocalAccounts().List()
			sort.Slice(p.Users, func(i, j int) bool { return p.Users[i].Name < p.Users[j].Name })
			p.Title = "用户管理"
		}
	}
	if o.app != nil && o.app.LocalAccounts() == nil && view == "owner-app" {
		m := o.app.Registration()
		p.OwnerAppID, p.OwnerOrigin, p.AuthOrigin = m.AppID, m.Origin, m.MIDOrigin
	}
	webui.Render(w, status, p)
}

func (o *Controller) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
	if r.URL.Path != "/owner" && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		http.NotFound(w, r)
		return
	}
	if r.Method == "GET" {
		o.mu.Lock()
		defer o.mu.Unlock()
		_, ok := o.session(r)
		switch r.URL.Path {
		case "/owner/users":
			if !ok {
				http.Error(w, "forbidden", 403)
				return
			}
			users, open := o.app.LocalAccounts().List()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"users": users, "registration": open})
		case "/owner", "/owner/login":
			if ok {
				http.Redirect(w, r, "/owner/application", 303)
				return
			}
			if o.cred == nil {
				o.page(w, 200, "owner-setup", "", "")
				return
			}
			o.page(w, 200, "owner-login", "", "")
		case "/owner/application":
			if !ok {
				http.Redirect(w, r, "/owner", 303)
				return
			}
			o.page(w, 200, "owner-app", "", "")
		default:
			http.Error(w, "method not allowed", 405)
		}
		return
	}
	if r.Method != "POST" {
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.Header.Get("Origin") != o.origin || len(r.Header.Values("Origin")) != 1 {
		http.Error(w, "forbidden", 403)
		return
	}
	if strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]) != "application/x-www-form-urlencoded" {
		http.Error(w, "invalid form", 400)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	v, e := url.ParseQuery(string(raw))
	if err != nil || e != nil {
		http.Error(w, "invalid form", 400)
		return
	}
	fields := map[string][]string{
		"/owner/users/create":       {"username", "password"},
		"/owner/users/password":     {"id", "password"},
		"/owner/users/disable":      {"id"},
		"/owner/users/enable":       {"id"},
		"/owner/users/registration": {"open"},
		"/owner/setup":              {"bootstrap", "password", "confirm"},
		"/owner/login":              {"password"},
		"/owner/password":           {"current", "password", "confirm"},
		"/owner/application/reveal": {"current"},
		"/owner/application/rotate": {"current", "confirm"},
		"/owner/logout":             {},
	}
	names, exists := fields[r.URL.Path]
	if !exists || len(v) != len(names) {
		http.Error(w, "invalid form", 400)
		return
	}
	for _, k := range names {
		if len(v[k]) != 1 {
			http.Error(w, "invalid form", 400)
			return
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	h, ok := o.session(r)
	if r.URL.Path == "/owner/logout" {
		delete(o.sessions, h)
		o.clearCookie(w)
		http.Redirect(w, r, "/owner", 303)
		return
	}
	// The global instance Owner is a single target. Bound password work and
	// guessing across all addresses, not a spoofable forwarding header.
	if r.URL.Path != "/owner/setup" && r.URL.Path != "/owner/login" && !ok {
		http.Error(w, "forbidden", 403)
		return
	}
	if !o.limiter.Allow() {
		http.Error(w, "too many attempts", 429)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/owner/users/") {
		users := o.app.LocalAccounts()
		switch r.URL.Path {
		case "/owner/users/create":
			err = users.Create(v.Get("username"), v.Get("password"), true)
		case "/owner/users/password":
			err = users.Password(v.Get("id"), "", v.Get("password"), true)
		case "/owner/users/disable", "/owner/users/enable":
			err = users.Disable(v.Get("id"), strings.HasSuffix(r.URL.Path, "/disable"))
		case "/owner/users/registration":
			if v.Get("open") != "true" && v.Get("open") != "false" {
				http.Error(w, "invalid registration setting", 400)
				return
			}
			err = users.SetRegistration(v.Get("open") == "true")
		}
		if err != nil {
			o.page(w, 409, "owner-app", "操作未完成，请检查用户名、密码或账号状态。", "")
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			http.Redirect(w, r, "/owner/application", 303)
			return
		}
		w.WriteHeader(204)
		return
	}
	fail := func(view string) { o.page(w, 403, view, "验证失败，请核对输入。", "") }
	switch r.URL.Path {
	case "/owner/setup":
		if o.cred != nil {
			http.Error(w, "already initialized", 409)
			return
		}
		d := sha256.Sum256([]byte(v.Get("bootstrap")))
		if subtle.ConstantTimeCompare(d[:], o.bootstrap[:]) != 1 || !localaccount.ValidPassword(v.Get("password")) || v.Get("password") != v.Get("confirm") {
			fail("owner-setup")
			return
		}
		if err = o.save(v.Get("password")); err != nil {
			http.Error(w, "owner storage unavailable", 503)
			return
		}
	case "/owner/login":
		if !o.verify(v.Get("password")) {
			fail("owner-login")
			return
		}
	case "/owner/password":
		if !o.verify(v.Get("current")) || !localaccount.ValidPassword(v.Get("password")) || v.Get("password") != v.Get("confirm") {
			fail("owner-app")
			return
		}
		if err = o.save(v.Get("password")); err != nil {
			http.Error(w, "owner storage unavailable", 503)
			return
		}
	case "/owner/application/reveal", "/owner/application/rotate":
		if o.app == nil || o.app.LocalAccounts() != nil {
			http.NotFound(w, r)
			return
		}
		if !o.verify(v.Get("current")) {
			fail("owner-app")
			return
		}
		var secret string
		if r.URL.Path == "/owner/application/rotate" {
			if v.Get("confirm") != "rotate" {
				http.Error(w, "confirmation required", 400)
				return
			}
			secret, err = o.app.RotateRegistrationSecret()
		} else {
			secret, err = o.app.RegistrationSecret()
		}
		if err != nil {
			http.Error(w, "registration storage unavailable", 503)
			return
		}
		o.page(w, 200, "owner-app", "登记凭据仅在当前页面显示。", secret)
		return
	}
	if !o.issue(w) {
		http.Error(w, "session capacity reached", 503)
		return
	}
	http.Redirect(w, r, "/owner/application", 303)
}
