package devicerelease

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveIntegrity(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	rev := strings.Repeat("a", 40)
	for name, data := range map[string]string{"cloudpiercer": "program", "LICENSE": "license", "DEVICE.md": "guide", "REVISION": rev + "\n"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	a := Archive{Platform: "darwin", Bytes: int64(buf.Len()), SHA256: fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))}
	exe, err := executable(buf.Bytes(), a, rev)
	if err != nil || string(exe) != "program" {
		t.Fatal(err)
	}
	if _, err := executable(buf.Bytes(), a, "other"); err == nil {
		t.Fatal("wrong revision")
	}
	buf.Bytes()[0] ^= 1
	if _, err := executable(buf.Bytes(), a, rev); err == nil {
		t.Fatal("tampered bytes")
	}
	s := Source{Directory: t.TempDir(), Tag: "device-v0.1.0-rc.1", Pin: strings.Repeat("0", 64)}
	if err := os.WriteFile(filepath.Join(s.Directory, "channels.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Fetch(context.Background(), "native", "darwin", "arm64"); err == nil || !strings.Contains(err.Error(), "pin mismatch") {
		t.Fatal(err)
	}
}
