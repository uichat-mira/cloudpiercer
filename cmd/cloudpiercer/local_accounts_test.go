package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/owner"
	"github.com/uichat-mira/cloudpiercer/internal/pairing"
	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
	"golang.org/x/time/rate"
)

func TestLocalManagement(t *testing.T) {
	const origin = "https://self.example"
	const pw = "local test password"
	dir := filepath.Join(t.TempDir(), "private")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(secretfile.Mkdir(dir))
	app, e := mid.NewLocalApplication(origin, dir)
	must(e)
	admin, e := owner.New(dir, origin, app)
	must(e)
	path := filepath.Join(dir, "bindings.json")
	must(secretfile.Write(path, []byte(`{"devices":[],"retired":[]}`)))
	reg := gateway.NewLocalRegistry()
	bindings, e := newLiveBindings(path, reg.Registry())
	must(e)
	p := &pairHTTP{origin: origin, owned: true, bindings: bindings, app: app, sessions: map[string]pairSession{}, adminRate: rate.NewLimiter(100, 100)}
	p.queue, e = pairing.New(p.canPair)
	must(e)
	mux := http.NewServeMux()
	app.EnableManagementUI(p.managementAccount)
	app.Register(mux)
	p.register(mux)
	admin.Register(mux)
	call := func(path string, form url.Values, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if form != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s got %d want %d", path, w.Code, status)
		}
		return w
	}
	cookie := func(w *httptest.ResponseRecorder, name string) *http.Cookie {
		t.Helper()
		for _, c := range w.Result().Cookies() {
			if c.Name == name {
				return c
			}
		}
		t.Fatal("cookie missing", name)
		return nil
	}
	credentials := func(name string) url.Values { return url.Values{"username": {name}, "password": {pw}} }
	call("/auth/register", credentials("bob"), nil, 403)
	call("/owner/users", nil, nil, 403)
	raw, e := os.ReadFile(filepath.Join(dir, "owner-bootstrap"))
	must(e)
	root := cookie(call("/owner/setup", url.Values{"bootstrap": {strings.TrimSpace(string(raw))}, "password": {pw}, "confirm": {pw}}, nil, 303), owner.Cookie)
	call("/owner/users/create", credentials("alice"), root, 204)
	call("/owner/users/registration", url.Values{"open": {"true"}}, root, 204)
	call("/auth/register", credentials("bob"), nil, 303)
	login := func(name string) *http.Cookie {
		w := call("/pair/verify", nil, nil, 200)
		return cookie(call("/auth/local", credentials(name), cookie(w, "__Host-cloudpiercer-flow"), 303), managementCookie)
	}
	a, b := login("alice"), login("bob")
	call("/owner/users", nil, a, 403)
	req := pairing.Request{DeviceID: "mac", Fingerprint: sha256.Sum256([]byte("test device"))}
	ticket, e := p.queue.Begin(req)
	must(e)
	fp := hex.EncodeToString(req.Fingerprint[:])
	call("/pair/approve", url.Values{"code": {ticket.UserCode}, "id": {"mac"}, "fingerprint": {fp}}, a, 200)
	time.Sleep(2100 * time.Millisecond)
	approval, e := p.queue.Claim(ticket.PollSecret, req)
	must(e)
	if !p.validApproval(approval) {
		t.Fatal("approval invalid")
	}
	must(bindings.change("mac", approval.Subject, "", fp, func(transport.Principal) {}))
	call("/pair/rename", url.Values{"id": {"mac"}, "fingerprint": {fp}, "name": {"foreign"}}, b, 409)
	call("/owner/users/disable", url.Values{"id": {approval.Subject}}, root, 204)
	call("/pair/rename", url.Values{"id": {"mac"}, "fingerprint": {fp}, "name": {"disabled"}}, a, 403)
	call("/owner/users/enable", url.Values{"id": {approval.Subject}}, root, 204)
	call("/pair/rename", url.Values{"id": {"mac"}, "fingerprint": {fp}, "name": {"old"}}, a, 403)
	a = login("alice")
	call("/pair/rename", url.Values{"id": {"mac"}, "fingerprint": {fp}, "name": {"mine"}}, a, 303)
	call("/pair/password", url.Values{"current": {pw}, "password": {pw + "2"}}, a, 303)
	call("/pair/rename", url.Values{"id": {"mac"}, "fingerprint": {fp}, "name": {"stale"}}, a, 403)
}
