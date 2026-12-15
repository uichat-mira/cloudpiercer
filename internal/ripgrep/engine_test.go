package ripgrep

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPinnedAssets(t *testing.T) {
	raw, err := os.ReadFile("assets/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Targets map[string]struct {
			SHA256 string
			Bytes  int64
		}
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	for target, item := range manifest.Targets {
		t.Run(target, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("assets", strings.ReplaceAll(target, "/", "-")+".gz"))
			if err != nil {
				t.Fatal(err)
			}
			reader, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			hash := sha256.New()
			n, err := io.Copy(hash, reader)
			if err != nil || n != item.Bytes || hex.EncodeToString(hash.Sum(nil)) != item.SHA256 {
				t.Fatalf("asset %d %x: %v", n, hash.Sum(nil), err)
			}
			if target == runtime.GOOS+"/"+runtime.GOARCH && !bytes.Equal(payload, data) {
				t.Fatal("wrong embedded platform asset")
			}
		})
	}
}

func TestEmbeddedRipgrep(t *testing.T) {
	if len(payload) == 0 {
		t.Skip("no approved embedded asset for this platform")
	}
	dir := t.TempDir()
	engine, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	version, err := engine.Command(t.Context(), "--version").Output()
	// The pinned upstream Linux ARM64 package omits the Git revision
	// from --version. Its exact identity is still fixed by the manifest.
	want := "ripgrep 15.0.0 (rev 3a612f88b8)"
	if runtime.GOOS == "linux" && runtime.GOARCH == "arm64" {
		want = "ripgrep 15.0.0"
	}
	first, _, _ := strings.Cut(string(version), "\n")
	if err != nil || strings.TrimSuffix(first, "\r") != want {
		t.Fatalf("unexpected engine: %s %v", version, err)
	}
	// Verify the extracted executable as well as the embedded asset.
	raw, err := os.ReadFile("assets/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Targets map[string]struct {
			SHA256 string
			Bytes  int64
		}
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	asset, ok := manifest.Targets[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		t.Fatal("missing pinned platform asset")
	}
	executable, err := os.ReadFile(engine.path)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(executable)
	if int64(len(executable)) != asset.Bytes || hex.EncodeToString(hash[:]) != asset.SHA256 {
		t.Fatal("extracted executable differs from pinned platform asset")
	}
	config := filepath.Join(dir, "rg-config")
	if err := os.WriteFile(config, []byte("--files\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RIPGREP_CONFIG_PATH", config)
	cmd := engine.Command(t.Context(), "--json", "--", "\\d+", "-")
	cmd.Stdin = strings.NewReader("٢\n")
	out, err := cmd.Output()
	if err != nil || !bytes.Contains(out, []byte("٢")) || !bytes.Contains(out, []byte("\"type\":\"match\"")) {
		t.Fatalf("native Unicode search: %s %v", out, err)
	}
}
