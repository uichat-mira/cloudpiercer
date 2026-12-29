package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTermuxRecoveryRoutes(t *testing.T) {
	for _, tc := range []struct {
		local           bool
		origin, install string
	}{
		{false, "", "https://cp.tomz.io"},
		{true, "https://private.example", "https://private.example/install.sh"},
	} {
		mux := http.NewServeMux()
		Register(mux, Page{Local: tc.local, Origin: tc.origin}, nil)
		get := func(route string) string {
			t.Helper()
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest("GET", route, nil))
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d", route, w.Code)
			}
			return w.Body.String()
		}
		for _, route := range []string{"/connect", "/download?channel=native"} {
			body := get(route)
			for _, want := range []string{"id=\"termux\"", "前台连接", "后台服务", "Ctrl+C", "无需重新配对", "~/workspace", "/pair/verify"} {
				if !strings.Contains(body, want) {
					t.Errorf("%s missing Termux help: %s", route, want)
				}
			}
			if strings.Contains(body, "完成后客户端以当前用户身份常驻") {
				t.Errorf("%s promises unattended startup", route)
			}
			if tc.local && strings.Contains(body, "cp.tomz.io") {
				t.Error("local guide points at hosted installer")
			}
		}
		if body := get("/download?channel=native"); !strings.Contains(body, ">curl -fsSL "+tc.install+" | sh</code>") {
			t.Error("wrong native installer")
		}
		if !tc.local {
			classic := get("/download")
			if strings.Contains(classic, "id=\"termux\"") || !strings.Contains(classic, "/download?channel=native#termux") {
				t.Error("Classic must direct Android users to Native help without showing Native choices")
			}
		}
		api := get("/api")
		for _, want := range []string{"id=\"cli-foreground\">cloudpiercer foreground</code>", "data-copy-target=\"cli-foreground\"", "/download?channel=native#termux"} {
			if strings.Count(api, want) != 1 {
				t.Error("missing or duplicate foreground action", want)
			}
		}
	}
}

func TestTermuxRecoveryForOfflinePhone(t *testing.T) {
	w := httptest.NewRecorder()
	Render(w, 200, Page{View: "manage", Section: "devices", Devices: []Device{
		{ID: "bound", OS: "android", Bound: true},
		{ID: "unbound", OS: "android"},
		{ID: "online", OS: "android", Online: true, Bound: true},
		{ID: "other", OS: "linux", Bound: true},
	}})
	body := w.Body.String()
	const href = "/download?channel=native#termux"
	first, _, _ := strings.Cut(body, "</article>")
	if w.Code != 200 || strings.Count(body, href) != 1 || !strings.Contains(first, href) {
		t.Error("recovery link must be on the paired offline Android row only")
	}
}
