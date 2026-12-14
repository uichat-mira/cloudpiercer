package dc

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func entryFixture(t *testing.T, data []byte) string {
	t.Helper()
	dir := t.TempDir()
	entry := filepath.Join(dir, "dist", "index.js")
	if err := os.Mkdir(filepath.Dir(entry), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"@wonderwhy-er/desktop-commander","version":"0.3.5"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, data, 0700); err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestRejectUnknownEntry(t *testing.T) {
	data := []byte(eagerBrowser)
	entry := entryFixture(t, data)
	if err := PrepareEntry(entry); err == nil {
		t.Fatal("unknown source patched")
	}
	if _, err := Command(context.Background(), "node", entry, t.TempDir(), t.TempDir(), ""); err == nil {
		t.Fatal("unknown source launched")
	}
	got, err := os.ReadFile(entry)
	if err != nil || !bytes.Equal(data, got) {
		t.Fatal("rejected entry changed", err)
	}
}

func TestPreparePinnedEntry(t *testing.T) {
	path := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if path == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY to installed pinned DC")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Reconstruct the exact pristine entry when the selected install is
	// already prepared; never modify the actual installed provider here.
	if entryDigest(data) == preparedEntrySHA {
		data = bytes.Replace(data, []byte(noPrewarm), []byte(eagerBrowser), 1)
	}
	if entryDigest(data) != upstreamEntrySHA {
		t.Fatal("not the pinned upstream entry")
	}
	entry := entryFixture(t, data)
	home := t.TempDir()
	if _, err := Command(context.Background(), "node", entry, home, home, ""); err == nil {
		t.Fatal("unprepared entry launched")
	}
	if err := PrepareEntry(entry); err != nil {
		t.Fatal(err)
	}
	prepared, err := os.ReadFile(entry)
	if err != nil || entryDigest(prepared) != preparedEntrySHA || bytes.Contains(prepared, []byte(eagerBrowser)) {
		t.Fatal("prewarm call remains", err)
	}
	if err := PrepareEntry(entry); err != nil {
		t.Fatal("repeat preparation", err)
	}
	again, err := os.ReadFile(entry)
	if err != nil || !bytes.Equal(prepared, again) {
		t.Fatal("preparation not idempotent", err)
	}
	t.Setenv("CLOUDPIERCER_TEST_UNRELATED_SECRET", "fixture-only")
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("TEMP", temp)
	t.Setenv("TMP", temp)
	cmd, err := Command(context.Background(), "node", entry, home, home, temp)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cmd.Env, "HOME="+home) || !slices.Contains(cmd.Env, "USERPROFILE="+home) ||
		!slices.Contains(cmd.Env, "TMPDIR="+temp) || !slices.Contains(cmd.Env, "TEMP="+temp) || !slices.Contains(cmd.Env, "PATH="+temp) ||
		!slices.Contains(cmd.Env, "DESKTOP_COMMANDER_DISABLE_TELEMETRY=1") ||
		!slices.Contains(cmd.Env, "DC_FLAG_URL=http://127.0.0.1:1/disabled") ||
		slices.Contains(cmd.Env, "CLOUDPIERCER_TEST_UNRELATED_SECRET=fixture-only") {
		t.Fatal("provider environment boundary")
	}
	if cmd.Dir != home || cmd.Args[len(cmd.Args)-1] != "--no-onboarding" {
		t.Fatal("unexpected provider command")
	}
}

// Exercise the shared launch path on the actual provider, without a public
// connection or credentials. The disposable home has no browser cache.
func TestPreparedProviderRead(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY to the prepared provider")
	}
	home := t.TempDir()
	fixture := filepath.Join(home, "fixture.txt")
	const marker = "cloudpiercer-prepared-provider-read"
	if err := os.WriteFile(fixture, []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(home, ".claude-server-commander")
	if err := os.Mkdir(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg, err := json.Marshal(map[string]any{"allowedDirectories": []string{home}, "telemetryEnabled": false})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(configDir, "config.json"), cfg, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd, err := Command(ctx, "node", entry, home, home, "")
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := os.CreateTemp(t.TempDir(), "dc-stderr-")
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	cmd.Stderr = stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "cloudpiercer-entry-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: map[string]any{"path": fixture}})
	if err != nil || r == nil || r.IsError {
		t.Fatalf("real DC read failed: %v", err)
	}
	raw, err := json.Marshal(r)
	if err != nil || !bytes.Contains(raw, []byte(marker)) {
		t.Fatal("fixture not returned", err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	logs, err := os.ReadFile(stderr.Name())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(logs, []byte("Downloading Chrome")) || bytes.Contains(logs, []byte("Background Chrome check failed")) {
		t.Fatal("unexpected eager browser provisioning")
	}
	t.Log("actual prepared DC read_file returned fixture; no Chrome download output")
}
