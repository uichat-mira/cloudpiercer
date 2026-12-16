package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
)

func TestReleaseSelection(t *testing.T) {
	for _, args := range [][]string{nil, {"-channel", "native"}, {"-rollback", "../saved"}, {"-rollback", "saved", "-tag", "other"}, {"-migrate", "-tag", "test", "-pin", "test"}} {
		if err := releaseUpdate(context.Background(), args); err == nil {
			t.Fatal("accepted incomplete selection", args)
		}
	}
	c := dc.Config{Node: "/node", Entry: "/dc", AllowedDirectories: []string{"/work"}, Tools: dc.GrantTools(true), AllowHostExecution: true}
	raw, _ := json.Marshal(c)
	if _, err := targetConfig(raw, "native", true); err == nil || !strings.Contains(err.Error(), "write_pdf") || !strings.Contains(err.Error(), "kill_process") {
		t.Fatal("missing grant delta", err)
	}
	c.Tools = dc.GrantTools(false)
	c.AllowHostExecution = false
	raw, _ = json.Marshal(c)
	if _, err := targetConfig(raw, "native", false); err == nil {
		t.Fatal("implicit migration")
	}
	data, err := targetConfig(raw, "native", true)
	var next dc.Config
	if err != nil || json.Unmarshal(data, &next) != nil || channelOf(next) != "native" || !sameGrant(c, next) {
		t.Fatal("grant changed", err)
	}
	if _, err := targetConfig(data, "classic", true); err == nil {
		t.Fatal("invented DC dependencies")
	}
	next.AllowHostExecution = true
	if sameGrant(c, next) {
		t.Fatal("grant change ignored")
	}
}

func TestReleaseSwapRecovery(t *testing.T) {
	dir := t.TempDir()
	files := []replacement{}
	for _, name := range []string{"cli", "service", "config"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if name != "config" {
			if err := os.WriteFile(path+".new", []byte("new"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		files = append(files, replacement{path, path + ".new", path + ".old"})
	}
	undo, err := swapFiles(files)
	if err == nil {
		t.Fatal("missing config accepted")
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f.live)
		if err != nil || string(data) != filepath.Base(f.live) {
			t.Fatal("not restored", err)
		}
	}
}

func TestReleaseLock(t *testing.T) {
	dir := t.TempDir()
	l, err := lockService(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if other, err := lockService(dir); err == nil {
		other.Close()
		t.Fatal("concurrent update")
	}
	device, err := lockPairedDevice(dir)
	if err != nil {
		t.Fatal(err)
	}
	device.Close()
}
