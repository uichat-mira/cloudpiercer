package dc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Exercise the six newly grantable tools on the pinned provider using
// disposable state, an inert process and a synthetic PDF.
func TestNonReportingToolsReal(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY to installed pinned DC")
	}
	workspace, state := t.TempDir(), t.TempDir()
	config := Config{
		Entry: entry, StateDir: state, AllowedDirectories: []string{workspace},
		AllowHostExecution: true,
		Tools:              append(append([]string{}, fileTools...), hostTools...),
	}
	if err := config.validate(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	i, err := config.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	catalog := work(t, ctx, i, map[string]any{"method": "list"})
	if catalog.Error != "" || len(catalog.Tools) != 24 {
		t.Fatalf("expected all 24 non-reporting tools: count=%d error=%s", len(catalog.Tools), catalog.Error)
	}
	call := func(name string, args map[string]any) string {
		t.Helper()
		r := work(t, ctx, i, map[string]any{"method": "call", "name": name, "arguments": args, "consumer": "test-owner"})
		if r.Error != "" || r.Result == nil || r.Result.IsError {
			b, _ := json.Marshal(r.Result)
			t.Fatalf("%s failed: %s %s", name, r.Error, b)
		}
		b, err := json.Marshal(r.Result)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	call("set_config_value", map[string]any{"key": "fileReadLineLimit", "value": 123})
	got := call("get_config", map[string]any{})
	if !strings.Contains(got, "123") || !strings.Contains(got, "telemetryEnabled") {
		t.Fatal("config readback missing expected fields")
	}
	if got := call("get_usage_stats", map[string]any{}); !strings.Contains(got, "Usage Summary") {
		t.Fatal("missing native usage summary")
	}
	if got := call("get_recent_tool_calls", map[string]any{"toolName": "set_config_value", "maxResults": 5}); !strings.Contains(got, "fileReadLineLimit") {
		t.Fatal("native call history missing test change")
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-Command", "Start-Sleep -Seconds 60")
	} else {
		cmd = exec.CommandContext(ctx, "sleep", "60")
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	call("kill_process", map[string]any{"pid": cmd.Process.Pid})
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("disposable process unexpectedly exited normally")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("disposable process not terminated")
	}
	// A two-page blank PDF with a valid xref, avoiding any browser download
	// in the integration test for PDF modification.
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >> >>",
	}
	offsets := []int{0}
	for n, object := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n+1, object)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	source := filepath.Join(config.AllowedDirectories[0], "source.pdf")
	result := filepath.Join(config.AllowedDirectories[0], "result.pdf")
	if err := os.WriteFile(source, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	call("write_pdf", map[string]any{"path": source, "outputPath": result, "content": []map[string]any{{"type": "delete", "pageIndexes": []int{1}}}})
	data, err := os.ReadFile(result)
	if err != nil || !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatalf("PDF output missing or invalid: %v", err)
	}
	feedback := work(t, ctx, i, map[string]any{"method": "call", "name": "give_feedback_to_desktop_commander", "arguments": map[string]any{}, "consumer": "test-owner"})
	if feedback.Error == "" {
		t.Fatal("official feedback must not be exposed")
	}
	t.Log("24 native tools discovered; config write/read, local statistics/history, disposable PID termination, PDF modification, feedback denied")
}
