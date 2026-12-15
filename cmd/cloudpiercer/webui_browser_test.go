package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/pairing"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
	"github.com/uichat-mira/cloudpiercer/internal/webui"
	"golang.org/x/time/rate"
)

// Opt-in native browser check using an isolated standalone handler, real
// binding state and pairing queue. No live account or device is affected.
func TestWebUIBrowser(t *testing.T) {
	module, chrome := os.Getenv("CLOUDPIERCER_PLAYWRIGHT_MODULE"), os.Getenv("CLOUDPIERCER_CHROME")
	if module == "" || chrome == "" {
		t.Skip("browser opt-in; see docs/web-ui.md")
	}
	b, _ := managementFixture(t)
	q, err := pairing.New(func(subject, id string) bool { return subject == "owner" && (id == "win" || id == "other") })
	if err != nil {
		t.Fatal(err)
	}
	pin := fmt.Sprintf("%x", sha256.Sum256([]byte("browser-fixture-pin")))
	principal, err := parsePin(pin)
	if err != nil {
		t.Fatal(err)
	}
	disconnect := func(transport.Principal) {}
	if err = b.change("win", "owner", "", pin, disconnect); err != nil {
		t.Fatal(err)
	}
	p := &pairHTTP{owner: "owner", admin: sha256.Sum256([]byte("browser-fixture")), slots: map[string]bool{"win": true, "other": true}, queue: q, bindings: b, adminRate: rate.NewLimiter(100, 100), deviceRate: rate.NewLimiter(100, 100), disconnect: disconnect, online: func(p transport.Principal) bool { return p == principal }}
	req := pairing.Request{DeviceID: "other", Fingerprint: sha256.Sum256([]byte("browser-fixture-request"))}
	ticket, err := q.Begin(req)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	webui.Register(mux, webui.Page{Managed: true}, nil)
	p.register(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		webui.Render(w, 200, webui.Page{View: "home", Title: "穿云", Managed: true, Endpoint: p.origin + "/mcp"})
	})
	srv := httptest.NewUnstartedServer(http.NewCrossOriginProtection().Handler(mux))
	p.origin = "http://" + srv.Listener.Addr().String()
	srv.Start()
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out := os.Getenv("CLOUDPIERCER_BROWSER_EVIDENCE")
	if out == "" {
		out = t.TempDir()
	}
	if err = os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	out, err = filepath.Abs(out)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", "../../scripts/web-ui-browser.cjs", srv.URL, ticket.UserCode, hex.EncodeToString(req.Fingerprint[:]), out)
	log, err := cmd.CombinedOutput()
	t.Logf("%s", log)
	if err != nil {
		t.Fatal(err)
	}
	slot, _ := b.slot("win")
	if *slot.Pin != "" {
		t.Fatal("browser did not revoke actual binding")
	}
	// A browser approval is only a queue approval, not a new binding.
	slot, _ = b.slot("other")
	if *slot.Pin != "" {
		t.Fatal("browser approval bound unclaimed credential")
	}
	time.Sleep(2100 * time.Millisecond)
	a, err := q.Claim(ticket.PollSecret, req)
	if err != nil || a.Subject != p.owner {
		t.Fatal("browser did not approve real request", err)
	}
}
