package dcgrant

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSearchDirectoryCrashRecovery(t *testing.T) {
	if state := os.Getenv("CP_REL018_CRASH_DIR"); state != "" {
		dir, err := openSearchDirectory(t.Context(), state)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println(dir.path)
		time.Sleep(time.Hour)
		return
	}
	state := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSearchDirectoryCrashRecovery$")
	cmd.Env = append(os.Environ(), "CP_REL018_CRASH_DIR="+state)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	abandoned := strings.TrimSpace(line)
	if _, err := os.Stat(abandoned); err != nil {
		t.Fatal(err)
	}
	live, err := openSearchDirectory(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer live.close()
	if _, err := os.Stat(abandoned); err != nil {
		t.Fatalf("removed a live generation: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	next, err := openSearchDirectory(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer next.close()
	if _, err := os.Stat(abandoned); !os.IsNotExist(err) {
		t.Fatalf("abandoned cache remains: %v", err)
	}
	if _, err := os.Stat(live.path); err != nil {
		t.Fatalf("removed another live generation: %v", err)
	}
}
