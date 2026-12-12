package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMIDConfiguration(t *testing.T) {
	dir := t.TempDir()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	jwks, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{"kty": "OKP", "crv": "Ed25519", "use": "sig", "alg": "EdDSA", "kid": "test-key", "x": enc(pub)}}})
	if err := os.WriteFile(filepath.Join(dir, "jwks.json"), jwks, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secret"), []byte(enc(make([]byte, 32))), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mid.json")
	cfg := map[string]any{"app_id": "app-instance-test", "jwks_file": "jwks.json", "app_secret_file": "secret", "mid_origin": "https://mid.example", "manifest_revision": 1,
		"devices":   []any{map[string]any{"id": "mac", "pin": strings.Repeat("1", 64)}},
		"consumers": []any{map[string]any{"account_id": "account-a", "mid_device_id": "terminal-a", "devices": []string{"mac"}}}}
	write := func() {
		t.Helper()
		b, _ := json.Marshal(cfg)
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	r, a, err := loadMID(path, "https://piercer.example/mcp")
	if err != nil || r == nil || a == nil {
		t.Fatalf("valid config: %v", err)
	}
	cfg["account_owned_devices"] = true
	write()
	if _, _, err := loadMID(path, "https://piercer.example/mcp"); err == nil {
		t.Fatal("mixed dynamic and static grants accepted")
	}
	delete(cfg, "devices")
	delete(cfg, "consumers")
	write()
	r, a, err = loadMID(path, "https://piercer.example/mcp")
	if err != nil || !r.Registry().AccountOwned() || !a.AllowsAccount("new-account") {
		t.Fatalf("account-owned config: %v", err)
	}
	cfg["app_secret_file"] = "missing"
	write()
	if _, _, err := loadMID(path, "https://piercer.example/mcp"); err == nil {
		t.Fatal("missing secret accepted")
	}
	for _, args := range [][]string{
		{"-mid-config", path},
		{"-mid-config", path, "-https-proxy", "-public-host", "piercer.example", "-registry", "other.json"},
		{"-mid-config", path, "-https-proxy", "-public-host", "piercer.example", "-token-file", "other"},
	} {
		if err := server(context.Background(), args); err == nil || !strings.Contains(err.Error(), "MID mode requires") {
			t.Fatalf("mode not rejected before startup: %v", err)
		}
	}
}
