package webui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/devicerelease"
)

func testCatalog(t *testing.T) *devicerelease.Catalog {
	t.Helper()
	c := devicerelease.Catalog{Tag: "device-v0.1.0-rc.2", Revision: strings.Repeat("a", 40), MinimumServer: strings.Repeat("b", 40)}
	for _, channel := range []string{"classic", "native"} {
		for _, target := range []string{"darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64", "windows-amd64"} {
			platform, arch, _ := strings.Cut(target, "-")
			name := "cloudpiercer-" + c.Tag + "-" + channel + "-" + target + ".zip"
			c.Archives = append(c.Archives, devicerelease.Archive{Channel: channel, Platform: platform, Arch: arch, Name: name, Bytes: 1, SHA256: fmt.Sprintf("%064x", len(c.Archives)+1)})
		}
	}
	data, _ := json.Marshal(c)
	result, err := devicerelease.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestDeviceCatalog(t *testing.T) {
	c := testCatalog(t)
	d, err := c.Resolve(c.Tag, "", "linux", "arm64", "")
	if err != nil || d.Channel != "classic" || d.Mirror != "" {
		t.Fatal(d, err)
	}
	for _, args := range [][5]string{
		{c.Tag, "native", "windows", "arm64", ""},
		{c.Tag, "other", "linux", "amd64", ""},
		{"device-v2.0.0", "classic", "linux", "amd64", ""},
		{c.Tag, "native", "linux", "amd64", "https://x/'"},
	} {
		if _, err := c.Resolve(args[0], args[1], args[2], args[3], args[4]); err == nil {
			t.Fatal(args)
		}
	}
	for _, mutate := range []func(*devicerelease.Catalog){
		func(c *devicerelease.Catalog) { c.Archives = c.Archives[:9] },
		func(c *devicerelease.Catalog) { c.Archives[0] = c.Archives[1] },
		func(c *devicerelease.Catalog) { c.Archives[0].Channel = "native" },
		func(c *devicerelease.Catalog) { c.Archives[0].SHA256 = "bad" },
		func(c *devicerelease.Catalog) { c.Tag = "device-v1.0.0" },
	} {
		bad := testCatalog(t)
		mutate(bad)
		data, _ := json.Marshal(bad)
		if _, err := devicerelease.Parse(data); err == nil {
			t.Fatal("invalid catalog accepted")
		}
	}
}

func TestChannelInstallers(t *testing.T) {
	mux := http.NewServeMux()
	get := func(path string, code int) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != code {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	registerPublic(mux, Page{}, nil, nil, "")
	get("/download?channel=native", 404)
	get("/device/native/install.sh", 404)
	if strings.Contains(get("/download", 200), "Native Beta") {
		t.Fatal("unpublished edition")
	}
	mux = http.NewServeMux()
	c := testCatalog(t)
	registerPublic(mux, Page{}, nil, c, "https://mirror.example/devices")
	get("/download?channel=invalid", 404)
	get("/download?channel=native&channel=classic", 404)
	get("/download?utm_source=chatgpt.com", 200)
	get("/device/native/install.sh?channel=classic", 404)
	if _, err := devicerelease.Parse([]byte(get("/device/channels.json", 200))); err != nil {
		t.Fatal(err)
	}
	for _, channel := range []string{"classic", "native"} {
		path := "/download"
		if channel == "native" {
			path += "?channel=native"
		}
		html := get(path, 200)
		if strings.Count(html, "/releases/download/") != 5 || !strings.Contains(html, "/device/"+channel+"/install.sh") {
			t.Fatal("wrong edition", path)
		}
		shortURL := "https://cp.tomz.io"
		if channel == "classic" {
			shortURL += "/classic"
		}
		for _, want := range []string{
			`id="short-install-unix">curl -fsSL ` + shortURL + ` | sh</code>`,
			`id="short-install-windows">irm ` + shortURL + `/ps | iex</code>`,
			`data-copy-target="short-install-unix"`,
			`data-copy-target="short-install-windows"`,
		} {
			if strings.Count(html, want) != 1 {
				t.Fatalf("%s missing or duplicate short command: %s", path, want)
			}
		}
		for _, ext := range []string{"sh", "ps1"} {
			script := get("/device/"+channel+"/install."+ext, 200)
			if channel == "classic" && script != get("/device/install."+ext, 200) {
				t.Fatal("wrong default")
			}
			if channel == "native" && (strings.Contains(script, "node") || !strings.Contains(script, "login")) {
				t.Fatal("native dependencies")
			}
			for _, a := range c.Archives {
				expected := a.Channel == channel && ((a.Platform == "windows") == (ext == "ps1"))
				if strings.Contains(script, a.SHA256) != expected || strings.Contains(script, a.Name) != expected {
					t.Fatal("archive mismatch", a.Name)
				}
			}
			var cmd *exec.Cmd
			if ext == "sh" && runtime.GOOS != "windows" {
				cmd = exec.Command("sh", "-n")
			}
			if ext == "ps1" && runtime.GOOS == "windows" {
				cmd = exec.Command("powershell.exe", "-NoProfile", "-Command", "$ErrorActionPreference='Stop'; [void][scriptblock]::Create([Console]::In.ReadToEnd())")
			}
			if cmd != nil {
				cmd.Stdin = bytes.NewBufferString(script)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v %s", err, out)
				}
			}
		}
	}
}

func TestAndroidCatalog(t *testing.T) {
	c := testCatalog(t)
	for _, channel := range []string{"classic", "native"} {
		c.Archives = append(c.Archives, devicerelease.Archive{
			Channel: channel, Platform: "android", Arch: "arm64",
			Name:  fmt.Sprintf("cloudpiercer-%s-%s-android-arm64.zip", c.Tag, channel),
			Bytes: 1, SHA256: strings.Repeat("a", 64),
		})
	}
	raw, _ := json.Marshal(c)
	parsed, err := devicerelease.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parsed.Resolve(c.Tag, "native", "android", "arm64", ""); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerPublic(mux, Page{}, nil, parsed, "")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/device/native/install.sh", nil))
	for _, fragment := range []string{"android-arm64)", "getprop", "pkg install -y termux-services"} {
		if !strings.Contains(w.Body.String(), fragment) {
			t.Fatalf("missing %s", fragment)
		}
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/download?channel=native", nil))
	if !strings.Contains(w.Body.String(), "Android · Termux") || !strings.Contains(w.Body.String(), "android-arm64.zip") {
		t.Fatal("missing Android download")
	}
	c.Archives = c.Archives[:len(c.Archives)-1]
	raw, _ = json.Marshal(c)
	if _, err := devicerelease.Parse(raw); err == nil {
		t.Fatal("incomplete Android release accepted")
	}
}

func TestCommunityInstall(t *testing.T) {
	const origin = "https://ce.example"
	mux := http.NewServeMux()
	registerPublic(mux, Page{Local: true, Origin: origin}, nil, testCatalog(t), "")
	check := func(path string, status int, wants ...string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "https://untrusted.example"+path, nil))
		if w.Code != status {
			t.Fatalf("%s: %d", path, w.Code)
		}
		body := w.Body.String()
		for _, bad := range []string{"untrusted.example", "cloud-piercer.tomzlab.cn", "cp.tomz.io", "Desktop Commander", "经典版", "Classic", "Mira ID", "Node.js", "-registry"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s leaked %s", path, bad)
			}
		}
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %s", path, want)
			}
		}
	}
	for _, path := range []string{"/download", "/download?channel=native", "/connect"} {
		check(path, 200, "curl -fsSL "+origin+"/install.sh | sh", "irm "+origin+"/install.ps1 | iex")
	}
	check("/api", 200, "cloudpiercer login -server "+origin, "cloudpiercer.exe login -server "+origin)
	check("/go", 200, "穿云 Go")
	check("/self-host", 200, "init-community.sh", "/absolute/path/to/config/operator.env")
	for _, prefix := range []string{"/", "/device/", "/device/native/"} {
		for _, ext := range []string{"sh", "ps1"} {
			check(prefix+"install."+ext, 200, "login -server '"+origin+"'", "SHA-256 mismatch", "Revision mismatch")
		}
	}
	for _, path := range []string{"/install.cjs", "/device/classic/install.sh", "/device/classic/install.ps1", "/download?channel=classic"} {
		check(path, 404)
	}
}
