package devicerelease

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Source is either the GitHub release or an explicitly selected offline copy.
type Source struct{ Directory, Tag, Pin, Mirror string }

func (s Source) read(ctx context.Context, name, url string, n int64) ([]byte, error) {
	var r io.Reader
	if s.Directory != "" {
		f, err := os.Open(filepath.Join(s.Directory, name))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		r = f
	} else {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		client := http.Client{Timeout: 5 * time.Minute}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 || res.Request.URL.Scheme != "https" {
			return nil, fmt.Errorf("release transfer failed: %s", res.Status)
		}
		r = res.Body
	}
	return io.ReadAll(io.LimitReader(r, n+1))
}

// Fetch checks the independently pinned manifest before selecting or executing any bytes.
func (s Source) Fetch(ctx context.Context, channel, platform, arch string) ([]byte, *Catalog, error) {
	if !version.MatchString(s.Tag) || !digest.MatchString(s.Pin) {
		return nil, nil, errors.New("expected -tag device-vX.Y.Z[-rc.N] and -pin SHA256 of channels.json")
	}
	raw, err := s.read(ctx, "channels.json", releaseBase+s.Tag+"/channels.json", 1<<20)
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > 1<<20 || fmt.Sprintf("%x", sha256.Sum256(raw)) != s.Pin {
		return nil, nil, errors.New("catalog pin mismatch")
	}
	c, err := Parse(raw)
	if err != nil {
		return nil, nil, err
	}
	d, err := c.Resolve(s.Tag, channel, platform, arch, s.Mirror)
	if err != nil {
		return nil, nil, err
	}
	data, err := s.read(ctx, d.Name, d.URL, d.Bytes)
	if err != nil && s.Directory == "" && d.Mirror != "" && ctx.Err() == nil {
		data, err = s.read(ctx, d.Name, d.Mirror, d.Bytes)
	}
	if err != nil {
		return nil, nil, err
	}
	exe, err := executable(data, d.Archive, c.Revision)
	return exe, c, err
}

func executable(data []byte, a Archive, rev string) ([]byte, error) {
	if int64(len(data)) != a.Bytes || fmt.Sprintf("%x", sha256.Sum256(data)) != a.SHA256 {
		return nil, errors.New("archive size or SHA-256 mismatch")
	}
	z, err := zip.NewReader(bytes.NewReader(data), a.Bytes)
	if err != nil {
		return nil, err
	}
	name := "cloudpiercer"
	if a.Platform == "windows" {
		name += ".exe"
	}
	expected := map[string]bool{name: true, "REVISION": true, "LICENSE": true, "DEVICE.md": true}
	var exe []byte
	for _, f := range z.File {
		if !expected[f.Name] || !f.Mode().IsRegular() {
			return nil, errors.New("unexpected archive entry")
		}
		delete(expected, f.Name)
		limit := int64(1 << 20)
		if f.Name == name {
			limit = 128 << 20
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(r, limit+1))
		r.Close()
		if err != nil || int64(len(b)) > limit {
			return nil, errors.New("invalid archive contents")
		}
		if f.Name == "REVISION" && string(b) != rev+"\n" {
			return nil, errors.New("archive revision mismatch")
		}
		if f.Name == name {
			exe = b
		}
	}
	if len(expected) != 0 || len(exe) == 0 {
		return nil, errors.New("incomplete archive")
	}
	return exe, nil
}
