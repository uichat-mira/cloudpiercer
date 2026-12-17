package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
)

func TestStandaloneDeviceCheck(t *testing.T) {
	base := t.TempDir()
	state, workspace := filepath.Join(base, "state"), filepath.Join(base, "work")
	for _, dir := range []string{state, workspace} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := filepath.Join(base, "dc.json")
	cfg := dc.Config{StateDir: state, AllowedDirectories: []string{workspace}, Tools: dc.NativeGrantTools(true), AllowHostExecution: true}
	save := func() {
		b, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(config, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save()
	t.Setenv("PATH", filepath.Join(base, "no-runtime"))
	old := deviceProvider
	t.Cleanup(func() { deviceProvider = old })
	deviceProvider = "native"
	args := []string{"-dc-config", config}
	if err := deviceCheck(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Tools) != 19 || !slices.Contains(cfg.Tools, "kill_process") {
		t.Fatal(cfg.Tools)
	}
	// No implicit downgrade of a legacy host grant or private path protection.
	cfg.Tools = dc.GrantTools(true)
	save()
	if err := deviceCheck(context.Background(), args); err == nil {
		t.Fatal("accepted unsupported legacy grant")
	}
	cfg.Tools = dc.NativeGrantTools(false)
	cfg.AllowedDirectories = []string{base}
	save()
	if err := deviceCheck(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	cfg.AllowedDirectories = []string{state}
	save()
	if err := deviceCheck(context.Background(), args); err == nil {
		t.Fatal("accepted private state in file grant")
	}
	cfg.AllowedDirectories = []string{workspace}
	save()
	deviceProvider = "dc"
	if err := deviceCheck(context.Background(), args); err == nil {
		t.Fatal("legacy preflight accepted absent provider")
	}
}
