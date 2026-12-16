package devicerelease

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"
	"time"
)

// Explicit post-publication check only. Never use CI credentials for public downloads.
func TestPublishedDownloads(t *testing.T) {
	path := os.Getenv("CP_RELEASE_CATALOG")
	if path == "" {
		t.Skip("set CP_RELEASE_CATALOG after publication")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != os.Getenv("CP_RELEASE_PIN") {
		t.Fatal("catalog pin mismatch")
	}
	c, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	client := http.Client{Timeout: 5 * time.Minute}
	fetch := func(url string, n int64) []byte {
		t.Helper()
		start := time.Now()
		r, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		if r.StatusCode != http.StatusOK || r.Request.URL.Scheme != "https" {
			t.Fatal(url, r.Status)
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, n+1))
		if err != nil || int64(len(data)) != n {
			t.Fatalf("%s: bytes=%d expected=%d err=%v", url, len(data), n, err)
		}
		t.Log(url, len(data), time.Since(start))
		return data
	}
	base := "https://github.com/uichat-mira/cloudpiercer/releases/download/" + c.Tag + "/"
	if !bytes.Equal(fetch(base+"channels.json", int64(len(raw))), raw) {
		t.Fatal("published catalog differs")
	}
	for _, a := range c.Archives {
		d, err := c.Resolve(c.Tag, a.Channel, a.Platform, a.Arch, os.Getenv("CP_RELEASE_MIRROR"))
		if err != nil {
			t.Fatal(err)
		}
		for _, url := range []string{d.URL, d.Mirror} {
			if url == "" {
				continue
			}
			if fmt.Sprintf("%x", sha256.Sum256(fetch(url, a.Bytes))) != a.SHA256 {
				t.Fatal("digest mismatch", url)
			}
		}
	}
}
