package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeCLICommands(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "not-installed")
	if err := nativeCLI(ctx, "help", nil); err != nil {
		t.Fatal(err)
	}
	if err := nativeCLI(ctx, "status", []string{"-dir", root}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		command string
		args    []string
		want    string
	}{
		{"start", []string{"-dir", root}, "not installed"},
		{"status", []string{"-dir", "relative"}, "absolute"},
		{"status", []string{"unexpected"}, "unexpected arguments"},
		{"update", nil, "not available"},
		{"help", []string{"unexpected"}, "no arguments"},
	} {
		if err := nativeCLI(ctx, tc.command, tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v", tc.command, err)
		}
	}
}

func TestNativeCLIRefusesClassic(t *testing.T) {
	root := filepath.Join(t.TempDir(), "classic")
	if err := createPrivateDir(root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "dc.json")
	original := []byte(`{"node":"legacy-node","entry":"legacy-entry"}`)
	if err := writeServiceFile(path, original); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"login", "start", "stop", "restart", "uninstall", "status"} {
		err := nativeCLI(context.Background(), command, []string{"-dir", root})
		if err == nil || !strings.Contains(err.Error(), "Classic installation") {
			t.Fatalf("%s: %v", command, err)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(original) {
		t.Fatal("Classic configuration changed", err)
	}
	if _, err := os.Stat(filepath.Join(root, "pair")); !os.IsNotExist(err) {
		t.Fatal("unexpected pairing change", err)
	}
}
