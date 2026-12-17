package webui

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNamedDevices(t *testing.T) {
	p := Page{View: "manage", Managed: true, Devices: []Device{{ID: "device-A12345678", Name: "书房 <Mac>", Bound: true}, {ID: "device-B12345678", Name: "书房 <Mac>", Bound: true}}}
	render := func(want ...string) {
		w := httptest.NewRecorder()
		Render(w, 200, p)
		for _, s := range want {
			if w.Code != 200 || !strings.Contains(w.Body.String(), s) || strings.Contains(w.Body.String(), "<Mac>") {
				t.Fatalf("view %s/%s missing %s or unsafe", p.View, p.Section, s)
			}
		}
	}
	render("重命名", "恢复系统名称", "复制设备 ID", "书房 &lt;Mac&gt;", "A12345678", "B12345678", `name="id" value="device-A12345678"`)
	p.Section = "authorizations"
	p.PATEnabled = true
	p.HasBoundDevice = true
	render(`name="device" value="device-A12345678"`, "书房 &lt;Mac&gt; · A12345678")
	p.View = "oauth-consent"
	p.ConsentDevices = []string{"device-B12345678"}
	render(`name="device" value="device-B12345678"`, "书房 &lt;Mac&gt; · B12345678")
}
