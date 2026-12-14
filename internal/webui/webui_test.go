package webui

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbeddedAssets(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux)
	request := func(method, path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	w := request("GET", IconPath)
	img, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || err != nil || w.Body.Len() > 256*1024 || img.Bounds().Dx() != 512 || img.Bounds().Dy() != 512 {
		t.Fatal("MID-compatible icon failed", w.Code, err)
	}
	w = request("GET", "/brand/cloudpiercer/theme.css")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") || !strings.Contains(w.Body.String(), "--brand-navy: #192b48") {
		t.Fatal("brand stylesheet unavailable")
	}
	if w := request("GET", "/brand/cloudpiercer/copy.js"); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Fatal("copy asset unavailable")
	}
	if w := request("HEAD", IconPath); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal("HEAD asset contract")
	}
	if w := request("POST", IconPath); w.Code != 405 {
		t.Fatal("asset mutation accepted")
	}
	if w := request("GET", "/brand/cloudpiercer/page.html"); w.Code != 404 {
		t.Fatal("arbitrary asset served")
	}
}

func TestPageBoundaries(t *testing.T) {
	w := httptest.NewRecorder()
	Render(w, 200, Page{View: "manage", Title: "我的设备", Code: "<script>alert(1)</script>", Devices: []Device{{ID: "win", State: "未配对"}}})
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "name=\"viewport\"") || !strings.Contains(body, "/brand/cloudpiercer/theme.css") || strings.Contains(body, "<script>") || strings.Contains(body, "action=\"/pair/revoke\"") {
		t.Fatal("unbound device or unsafe page")
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "form-action 'self'") || strings.Contains(csp, "unsafe-inline") || !strings.Contains(csp, "script-src 'self'") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("page weakened security headers")
	}
	w = httptest.NewRecorder()
	Render(w, 200, Page{View: "home", Title: "穿云", Hosted: true, Managed: true, Endpoint: "https://example.test/mcp"})
	if !strings.Contains(w.Body.String(), "href=\"/pair/verify\"") || strings.Contains(w.Body.String(), "action=\"/pair/revoke\"") {
		t.Fatal("public page has no management entry or exposes protected form")
	}
}

func TestProductNavigation(t *testing.T) {
	render := func(p Page) string {
		t.Helper()
		w := httptest.NewRecorder()
		Render(w, 200, p)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	home := render(Page{View: "home", Hosted: true, Managed: true, OwnerEnabled: true})
	for _, want := range []string{"使用 Mira ID 登录", "我的设备", "安装客户端", "下载客户端", "实例管理员入口", "/download"} {
		if !strings.Contains(home, want) {
			t.Fatalf("missing home entry %q", want)
		}
	}
	if strings.Contains(home, "/auth/login") {
		t.Fatal("duplicate hosted login entry")
	}
	manage := render(Page{View: "manage", Title: "我的设备", Hosted: true, Managed: true, DelegationEnabled: true, Account: "account-a", AuthOrigin: "https://mid.example"})
	for _, want := range []string{"我的设备", "添加设备", "还没有设备", "已有短码", "/pair/authorizations", "/pair/connection", "popovertarget=\"add-device\""} {
		if !strings.Contains(manage, want) {
			t.Fatalf("missing device journey %q", want)
		}
	}
	if strings.Contains(manage, "/auth/login") {
		t.Fatal("management sends user into another login flow")
	}
	for _, absent := range []string{"id=\"authorizations\"", "id=\"connection\"", "id=\"download\""} {
		if strings.Contains(manage, absent) {
			t.Fatalf("device route stacks unrelated content: %s", absent)
		}
	}
	download := render(Page{View: "download"})
	if !strings.Contains(download, "device-install.md") || !strings.Contains(download, "actions/workflows/ci.yml") {
		t.Fatal("download route missing real resources")
	}
	disabled := render(Page{View: "manage", Section: "connection", Hosted: true, Managed: true, OwnerEnabled: true})
	if !strings.Contains(disabled, "本实例使用 Mira ID 原生授权") || strings.Contains(disabled, "OAuth 配置") || !strings.Contains(disabled, "实例管理员入口") {
		t.Fatal("management must reflect actual OAuth capability and expose secondary owner navigation")
	}
	owner := render(Page{View: "owner-login", Hosted: true, Managed: true, OwnerEnabled: true})
	if !strings.Contains(owner, "使用 Mira ID 登录我的设备") || !strings.Contains(owner, "action=\"/owner/login\"") {
		t.Fatal("owner and product navigation not distinct")
	}
	standalone := render(Page{View: "home", Managed: true})
	if strings.Contains(standalone, "使用 Mira ID 登录") {
		t.Fatal("standalone advertised MID login")
	}
}

func TestConsentCallbackPolicy(t *testing.T) {
	const base = "default-src 'none'; style-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	const callback = "https://chatgpt.com/connector_platform_oauth_redirect?code=fixture&state=fixture"
	w := httptest.NewRecorder()
	Render(w, 200, Page{View: "oauth-consent", ConsentRedirect: callback})
	if w.Header().Get("Content-Security-Policy") != base || w.Header().Get("Refresh") != "" || !strings.Contains(w.Body.String(), "action=\"/oauth/consent\"") {
		t.Fatal("consent must remain a same-origin form")
	}
	w = httptest.NewRecorder()
	Render(w, 200, Page{View: "oauth-return", OAuthReturnURL: callback})
	if w.Header().Get("Content-Security-Policy") != strings.Replace(base, "form-action 'self'", "form-action 'none'", 1) ||
		w.Header().Get("Refresh") != "0; url="+callback || w.Header().Get("Location") != "" ||
		w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" ||
		strings.Contains(w.Body.String(), "<form") || !strings.Contains(w.Body.String(), "href=\"https://chatgpt.com/connector_platform_oauth_redirect?code=fixture&amp;state=fixture\"") {
		t.Fatal("callback must use a fresh no-form, no-referrer document with link fallback")
	}
}
