//go:build !windows

package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the actual HTTP installer with a simulated Android shell. No network,
// real Termux profile, service, or network account is used.
func TestTermuxInstaller(t *testing.T) {
	for _, tc := range []struct {
		label, mode, origin, bad, want string
	}{
		{"default", "", "", "", "login -foreground -server https://cloud-piercer.tomzlab.cn"},
		{"recovery", "1", "https://ce.example", "", "login -foreground -server https://ce.example"},
		{"managed", "2", "https://ce.example", "", "services\nlogin -server https://ce.example"},
		{"cancel", "x", "", "", ""},
		{"digest", "1", "", "digest", ""},
		{"revision", "1", "", "revision", ""},
	} {
		t.Run(tc.label, func(t *testing.T) {
			c := publishedDevices()
			d, err := c.Resolve(c.Tag, "native", "android", "arm64", "")
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			registerPublic(mux, Page{Local: tc.origin != "", Origin: tc.origin}, nil, c, "")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest("GET", "/device/native/install.sh", nil))
			if w.Code != 200 {
				t.Fatal(w.Code)
			}
			dir := t.TempDir()
			put := func(name, value string) {
				p := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			put("tty", tc.mode+"\n")
			put("etc/profile.d/start-services.sh", "echo services >> \"$PREFIX/trace\"\n")
			put("trace", "")
			script := strings.NewReplacer("[ -t 1 ]", "true", "/dev/tty", "\"$PREFIX/tty\"", "[ -x /system/bin/getprop ]", "true").Replace(w.Body.String())
			stubs := `
uname() { case "$1" in -s) echo Linux ;; -m) echo aarch64 ;; esac; }
curl() { : > "$zip"; }
sha256sum() { echo "$SHA  -"; }
sv() { exit 71; }
pkg() { exit 72; }
unzip() {
  echo "$REV" > "$tmp/REVISION"
  printf '%s\n' '#!/bin/sh' 'echo "$*" >> "$PREFIX/trace"' > "$tmp/cloudpiercer"
}
`
			digest, rev := d.SHA256, c.Revision
			if tc.bad == "digest" {
				digest = "wrong"
			}
			if tc.bad == "revision" {
				rev = "wrong"
			}
			cmd := exec.Command("sh", "-c", stubs+script)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "PREFIX=" + dir, "TMPDIR=" + dir, "REV=" + rev, "SHA=" + digest}
			out, err := cmd.CombinedOutput()
			trace, readErr := os.ReadFile(filepath.Join(dir, "trace"))
			if readErr != nil || (err == nil) != (tc.want != "") || strings.TrimSpace(string(trace)) != tc.want {
				t.Fatalf("trace=%q err=%v read=%v output=%s", trace, err, readErr, out)
			}
			if tc.bad != "" && !strings.Contains(string(out), "mismatch") {
				t.Fatalf("missing integrity refusal: %s", out)
			}
		})
	}
}
