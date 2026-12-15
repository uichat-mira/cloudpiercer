//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

// Same pinned fixture and workload as DC test-process-state-detection.js.
// These are real native shell/pipe/record observations, not a deque benchmark.
func TestDCOutputCapacity(t *testing.T) {
	if os.Getenv("CP_DC_ORACLE") != "1" || os.Getenv("CP_REL019_HEAVY") != "1" {
		t.Skip("pinned DC high-volume fixture is opt-in")
	}
	checkout, node := os.Getenv("CP_DC_CHECKOUT"), os.Getenv("CP_DC_NODE")
	if checkout == "" || node == "" {
		t.Fatal("set oracle paths")
	}
	dir := t.TempDir()
	p, err := Start(t.Context(), ownerForTest(t), ShellOptions{
		Shell: "/bin/sh", Dir: dir, Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin"},
		Command: "exec " + quoteShell(node) + " " + quoteShell(filepath.Join(checkout, "test", "fixtures", "stderr-prompt-repl.js")) + " python",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := p.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	waitForText(t, p, ">>> ")
	waitPrompt(t, p, ">>> ")
	start := time.Now()
	if _, err := p.Interact(t.Context(), "lines 3000000 10", false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		page, err := p.Read(-1, nil)
		if err != nil {
			t.Fatal(err)
		}
		status, err := p.Status()
		if err != nil {
			t.Fatal(err)
		}
		if page.TotalLines >= 3000000 && status.Prompt == ">>> " {
			if page.EvictedLines != 0 || page.TotalLines != 3000001 || len(page.Lines) != 1 || page.Lines[0] != ">>> " {
				t.Fatalf("unexpected full output: %+v", page)
			}
			break
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("output not complete: lines=%d status=%+v", page.TotalLines, status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, at := range []int{1, 1234567, 2999000} {
		page, err := p.Read(at, new(1000))
		if err != nil || len(page.Lines) != 1000 || page.EvictedLines != 0 {
			t.Fatal(page.TotalLines, len(page.Lines), err)
		}
		for _, line := range page.Lines {
			if line != "XXXXXXXXXX" {
				t.Fatalf("line at %d: %q", at, line)
			}
		}
	}
	t.Logf("real process retained 3,000,000 lines in %s; indexed pages exact", time.Since(start))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	start = time.Now()
	reply, err := p.Interact(ctx, "stream 750000 10 10000", true)
	if err != nil || reply.TimedOut || reply.Status.Phase != localsession.Attached || reply.Status.Prompt != ">>> " {
		t.Fatalf("stream interaction status=%+v timeout=%v err=%v", reply.Status, reply.TimedOut, err)
	}
	const wantLines = 750000
	if got := strings.Count(reply.Output, "XXXXXXXXXX"); got != wantLines {
		t.Fatalf("stream response missing lines: %d of %d, bytes=%d", got, wantLines, len(reply.Output))
	}
	if outputlog.UTF16Units(reply.Output) != wantLines*11-1 {
		t.Fatalf("unexpected stream output units: %d", outputlog.UTF16Units(reply.Output))
	}
	t.Logf("real 750,000-line streamed interaction returned all lines in %s", time.Since(start))
}
