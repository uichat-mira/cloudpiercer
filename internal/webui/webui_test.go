package webui

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbeddedAssets(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, Page{}, nil)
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
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") || !strings.Contains(w.Body.String(), "--container-max:1200px") {
		t.Fatal("brand stylesheet unavailable")
	}
	if w := request("GET", "/brand/cloudpiercer/copy.js"); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Fatal("copy asset unavailable")
	}
	for _, route := range []string{"/install.sh", "/install.ps1", "/install.cjs"} {
		if w := request("GET", route); w.Code != 200 || w.Body.Len() == 0 || w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Fatalf("installer unavailable: %s", route)
		}
		if w := request("HEAD", route); w.Code != 200 || w.Body.Len() != 0 {
			t.Fatalf("installer HEAD: %s", route)
		}
		if w := request("POST", route); w.Code != 405 {
			t.Fatalf("installer mutation: %s", route)
		}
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

func TestWebAppManifest(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, Page{}, nil)
	get := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	const path = "/brand/cloudpiercer/site.webmanifest"
	w := get("GET", path)
	var manifest struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		ShortName string `json:"short_name"`
		StartURL  string `json:"start_url"`
		Scope     string `json:"scope"`
		Display   string `json:"display"`
		Icons     []struct{ Src, Sizes, Type, Purpose string }
	}
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/manifest+json" || w.Header().Get("Cache-Control") != "no-cache" || json.Unmarshal(w.Body.Bytes(), &manifest) != nil || manifest.ID != "/" || manifest.Name != "穿云 Cloudpiercer" || manifest.ShortName != "穿云" || manifest.StartURL != "/" || manifest.Scope != "/" || manifest.Display != "standalone" || len(manifest.Icons) != 2 {
		t.Fatal("invalid web app manifest")
	}
	for _, icon := range manifest.Icons {
		w := get("GET", icon.Src)
		img, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
		if w.Code != 200 || err != nil || icon.Type != "image/png" || icon.Purpose != "any" {
			t.Fatal("invalid manifest icon", icon.Src, err)
		}
		if (icon.Sizes == "192x192" && img.Bounds().Dx() == 192 && img.Bounds().Dy() == 192) || (icon.Sizes == "512x512" && img.Bounds().Dx() == 512 && img.Bounds().Dy() == 512) {
			continue
		}
		t.Fatal("wrong manifest icon dimensions", icon.Src)
	}
	if w := get("HEAD", path); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal("manifest HEAD")
	}
	if w := get("POST", path); w.Code != 405 {
		t.Fatal("manifest mutation")
	}
	for _, view := range []string{"home", "download", "guide", "self-host", "manage"} {
		w := httptest.NewRecorder()
		Render(w, 200, Page{View: view})
		if !strings.Contains(w.Body.String(), `rel="manifest" href="`+path+`"`) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "manifest-src 'self'") {
			t.Fatal("manifest missing or blocked", view)
		}
	}
}

func TestVersionedPresentationAssets(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, Page{}, nil)
	page := httptest.NewRecorder()
	Render(page, 200, Page{View: "home", Title: "穿云"})
	for _, name := range []string{"theme.css", "copy.js"} {
		content, err := assets.ReadFile("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		path := "/brand/cloudpiercer/" + name + "?" + assetVersion(content)
		if !strings.Contains(page.Body.String(), path) {
			t.Fatalf("page does not reference current %s", name)
		}
		for _, tc := range []struct {
			url, cache string
			status     int
		}{
			{path, "public, max-age=31536000, immutable", 200},
			{"/brand/cloudpiercer/" + name, "no-cache", 200},
			{"/brand/cloudpiercer/" + name + "?v=obsolete", "", 404},
		} {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest("GET", tc.url, nil))
			if w.Code != tc.status || w.Header().Get("Cache-Control") != tc.cache {
				t.Fatalf("%s: %d %s", tc.url, w.Code, w.Header().Get("Cache-Control"))
			}
			if tc.status == 200 && !bytes.Equal(w.Body.Bytes(), content) {
				t.Fatal("wrong asset body")
			}
		}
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
	for _, want := range []string{"href=\"/pair/verify\">登录</a>", "登录", "下载客户端", "实例管理员入口", "/download"} {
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
	if !strings.Contains(download, "href=\"/self-host\"") || !strings.Contains(download, "https://github.com/uichat-mira/cloudpiercer/releases") || !strings.Contains(download, "首个正式版本尚未发布") {
		t.Fatal("download route must show the actual release channel and unpublished state")
	}
	for _, want := range []string{"Node.js 22.12+", "Desktop Commander 0.3.5", "install.sh | sh", "install.ps1 | iex", "data-copy-target=\"install-unix\""} {
		if !strings.Contains(download, want) {
			t.Fatalf("missing installation instruction: %s", want)
		}
	}
	for _, old := range []string{"actions/workflows/ci.yml"} {
		if strings.Contains(download, old) {
			t.Fatalf("obsolete download presentation: %s", old)
		}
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

func TestGuideInstallCommands(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, Page{}, nil)
	for _, route := range []string{"/connect", "/download?channel=native"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", route, nil))
		for _, cmd := range []string{"curl -fsSL https://cloud-piercer.tomzlab.cn/device/native/install.sh | sh", "irm https://cloud-piercer.tomzlab.cn/device/native/install.ps1 | iex", `data-copy-target="install-unix"`, `data-copy-target="install-windows"`} {
			if strings.Count(w.Body.String(), cmd) != 1 {
				t.Errorf("%s missing or duplicate %s", route, cmd)
			}
		}
	}
}

func TestPublicConnectionGuide(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, Page{}, nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/connect", nil))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, want := range []string{"连接方法", "安装并启动客户端", "穿云 Go", "经典版", "无需 Node.js", "cloudpiercer status", `href="/download?channel=native"`, "配对设备", "接入智能体", "href=\"/pair/connection\"", "href=\"/download\""} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("missing %q", want)
		}
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/connect", nil))
	if w.Code != 405 {
		t.Fatal(w.Code)
	}
}

func TestPublicSelfHost(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, Page{}, nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/self-host", nil))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, want := range []string{"私有化部署", "CP_AUTH_FLAG=-registry", "docker compose", "非全新实例初始化器", "href=\"/connect\""} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("missing %q", want)
		}
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/self-host", nil))
	if w.Code != 405 {
		t.Fatal(w.Code)
	}
}

func TestOrganizationCredit(t *testing.T) {
	w := httptest.NewRecorder()
	Render(w, 200, Page{View: "home", OwnerEnabled: true})
	body := w.Body.String()
	_, foot, ok := strings.Cut(body, `<footer class="pubfoot">`)
	if !ok {
		t.Fatal("footer missing")
	}
	foot, _, _ = strings.Cut(foot, "</footer>")
	if foot != `<a href="https://github.com/uichat-mira" target="_blank" rel="noopener noreferrer">Developed by Tomz · Mira Organization</a>` {
		t.Fatal("footer must only contain the developer credit", foot)
	}
}

func TestSharedAccountDrawer(t *testing.T) {
	for _, section := range []string{"", "connection", "authorizations", "settings", "pairing"} {
		w := httptest.NewRecorder()
		Render(w, 200, Page{View: "manage", Section: section, Title: "fixture title", Hosted: true, Managed: true, SignedIn: true, OwnerEnabled: true, Account: "真实账户", AuthOrigin: "https://mid.example", DelegationEnabled: true})
		body := w.Body.String()
		for _, want := range []string{`popovertarget="nav-drawer"`, `class="account-name">真实账户`, `href="https://mid.example/account"`, `action="/pair/logout"`, `aria-label="移动端导航"`} {
			if !strings.Contains(body, want) {
				t.Fatal(section, want)
			}
		}
		if strings.Count(body, `href="/owner"`) != 1 || strings.Count(body, `action="/pair/logout"`) != 1 || strings.Contains(body, "topbar__title") || strings.Contains(body, "owner-link") {
			t.Fatal("duplicate navigation", section)
		}
	}
	w := httptest.NewRecorder()
	Render(w, 200, Page{View: "manage", Managed: true, Account: "local-user"})
	if strings.Contains(w.Body.String(), `action="/pair/logout"`) || strings.Contains(w.Body.String(), "管理 Mira ID") || !strings.Contains(w.Body.String(), `class="account-name">local-user`) {
		t.Fatal("local identity presentation")
	}
	w = httptest.NewRecorder()
	Render(w, 200, Page{View: "owner-app", Hosted: true, Managed: true, OwnerEnabled: true})
	if strings.Count(w.Body.String(), `action="/owner/logout"`) != 1 || strings.Contains(w.Body.String(), `action="/pair/logout"`) || !strings.Contains(w.Body.String(), `class="account-name">admin`) {
		t.Fatal("owner identity presentation")
	}
}

func TestPublicHeaderLogin(t *testing.T) {
	for _, tc := range []struct {
		name string
		nav  Page
		href string
	}{
		{"hosted-managed", Page{Hosted: true, Managed: true, OwnerEnabled: true}, "/pair/verify"},
		{"hosted", Page{Hosted: true}, "/auth/login"},
		{"standalone-managed", Page{Managed: true}, "/pair/verify"},
		{"owner-only", Page{OwnerEnabled: true}, "/owner"},
		{"no-login", Page{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			Register(mux, tc.nav, nil)
			for _, route := range []string{"/", "/download", "/connect", "/self-host"} {
				w := httptest.NewRecorder()
				if route == "/" {
					data := tc.nav
					data.View = "home"
					Render(w, 200, data)
				} else {
					mux.ServeHTTP(w, httptest.NewRequest("GET", route, nil))
				}
				body := w.Body.String()
				header, _, ok := strings.Cut(body, "</nav>")
				if !ok || w.Code != 200 {
					t.Fatal(route, w.Code)
				}
				if tc.href == "" {
					if strings.Contains(header, ">登录</a>") {
						t.Fatal(route, "unavailable login")
					}
					continue
				}
				if !strings.Contains(header, "href=\""+tc.href+"\">登录</a>") || strings.Count(body, ">登录</a>") != 1 {
					t.Fatal(route, "missing or duplicate login entry")
				}
			}
		})
	}
}

func TestCompactAuthorizationDetails(t *testing.T) {
	callback := "https://client.example/" + strings.Repeat("callback-", 24)
	w := httptest.NewRecorder()
	Render(w, 200, Page{View: "manage", Section: "authorizations", Hosted: true, Managed: true, SignedIn: true, Account: "fixture", DelegationEnabled: true, Authorizations: []Authorization{
		{ID: "oauth-fixture", Client: "Long OAuth client", Kind: "oauth", Status: "reauthorize", Callback: callback, Devices: []string{"device-a", "device-b"}, Expires: "current-expiry", AbsoluteExpires: "absolute-expiry", LastUsed: "last-use"},
		{ID: "pat-fixture", Client: "PAT fixture", Kind: "pat", Devices: []string{"device-c"}, Expires: "permanent", AbsoluteExpires: "permanent", LastUsed: "never"},
	}})
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	body := w.Body.String()
	_, rows, ok := strings.Cut(body, `class="set-card authz-list"`)
	if !ok {
		t.Fatal("authorization list missing")
	}
	rows, _, ok = strings.Cut(rows, "</section>")
	if !ok {
		t.Fatal("authorization list boundary missing")
	}
	for _, want := range []string{"Long OAuth client", "PAT fixture", "需重新授权", `data-auth-kind="oauth"`, `data-auth-kind="pat"`, `popovertarget="grant-0"`, `popovertarget="grant-1"`} {
		if !strings.Contains(rows, want) {
			t.Fatal("missing row", want)
		}
	}
	for _, detail := range []string{callback, "device-a", "current-expiry", "absolute-expiry", "last-use", "授权详情"} {
		if strings.Contains(rows, detail) {
			t.Fatal("details in compact list", detail)
		}
	}
	for _, want := range []string{callback, "device-a、device-b", "current-expiry", "absolute-expiry", "last-use", `action="/pair/pat/replace"`, `action="/pair/authorization/revoke"`} {
		if !strings.Contains(body, want) {
			t.Fatal("missing detail", want)
		}
	}
}

func TestSettingsPresentation(t *testing.T) {
	revision := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name, role string
		hosted     bool
	}{{"alice", "Mira ID", true}, {"local-owner", "本地实例", false}} {
		w := httptest.NewRecorder()
		Render(w, 200, Page{View: "manage", Section: "settings", Account: tc.name, Hosted: tc.hosted, SignedIn: tc.hosted, Managed: true, AuthOrigin: "https://mid.example", Endpoint: "https://hidden.example/mcp", ServerRevision: revision, ServerModified: "true"})
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		_, body, ok := strings.Cut(w.Body.String(), `<div class="settings">`)
		if !ok {
			t.Fatal("settings missing")
		}
		for _, want := range []string{tc.name, tc.role, `data-theme-select`, `value="system"`, `value="light"`, `value="dark"`, IconPath, "穿云 Cloudpiercer", "无形之智，触及万物。", `data-server-revision="` + revision + `"`, "含本地修改", "MIT 许可证"} {
			if !strings.Contains(body, want) {
				t.Fatal("missing setting", want)
			}
		}
		for _, old := range []string{"hidden.example", "登录方式", "会话", "管理 Mira ID", "下载客户端", "data-theme-choice"} {
			if strings.Contains(body, old) {
				t.Fatal("obsolete setting", old)
			}
		}
	}
	w := httptest.NewRecorder()
	Render(w, 200, Page{View: "manage", Section: "settings", ServerRevision: "unknown"})
	if !strings.Contains(w.Body.String(), "修订未知") || strings.Contains(w.Body.String(), "data-server-revision") {
		t.Fatal("unknown build identity must not be fabricated")
	}
}

func TestGoOverview(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, Page{}, nil)
	get := func(method, path string, code int) string {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != code {
			t.Fatalf("%s %s: %d", method, path, w.Code)
		}
		return w.Body.String()
	}
	for _, item := range []string{`href="/go"`, "穿云 Go"} {
		if !strings.Contains(get("GET", "/download", 200), item) {
			t.Errorf("missing %s", item)
		}
	}
	body := get("GET", "/go", 200)
	if !strings.Contains(body, "交互菜单") || !strings.Contains(body, "<code>cloudpiercer</code>") {
		t.Error("missing terminal menu intro")
	}
	for _, row := range []string{
		"Apple 芯片</small></th><td>12.04</td><td>21.53</td>",
		"Intel</small></th><td>12.79</td><td>未实测</td>",
		"x64</small></th><td>13.69</td><td>17.97</td>",
		"x64</small></th><td>12.83</td><td>17.84</td>",
		"ARM64</small></th><td>11.68</td><td>未实测</td>",
	} {
		if !strings.Contains(body, row) {
			t.Errorf("missing platform row %q", row)
		}
	}
	for _, item := range []string{"Apple 芯片", "Intel", "Linux", "Windows", "21.53", "17.97", "17.84", "工作集", "RSS", "21.52", "167.66", "825.73", "614.40", "29 字节", "paired.csv", "kill_process", "get_config", "set_config_value", "get_usage_stats", "get_recent_tool_calls", "write_pdf", "/download?channel=native"} {
		if !strings.Contains(body, item) {
			t.Errorf("missing %s", item)
		}
	}
	get("HEAD", "/go", 200)
	get("POST", "/go", 405)
}

func TestPublicAPIReference(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, Page{}, nil)
	for method, want := range map[string]int{"GET": 200, "HEAD": 200, "POST": 405} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api", nil))
		if w.Code != want {
			t.Errorf("%s /api: %d", method, w.Code)
			continue
		}
		if method != "GET" {
			continue
		}
		body := w.Body.String()
		for _, fragment := range []string{`id="cli-menu">cloudpiercer</code>`, `data-copy-target="cli-menu"`, "方向键", "./cloudpiercer login", `.\cloudpiercer.exe login`} {
			if !strings.Contains(body, fragment) {
				t.Errorf("missing first-run syntax %q", fragment)
			}
		}
		if !strings.Contains(body, `href="/api" aria-current="page">API</a>`) {
			t.Error("missing API navigation")
		}
		for _, cmd := range []string{"login", "status", "start", "stop", "restart", "version", "help", "update -h", "uninstall"} {
			id := "cli-" + strings.Fields(cmd)[0]
			if strings.Count(body, `id="`+id+`">cloudpiercer `+cmd+`</code>`) != 1 || strings.Count(body, `data-copy-target="`+id+`"`) != 1 {
				t.Errorf("missing copyable %s", cmd)
			}
		}
	}
}
