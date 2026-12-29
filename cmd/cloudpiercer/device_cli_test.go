package main

import (
	"context"
	"errors"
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
		{"foreground", []string{"-dir", root}, "not installed"},
		{"start", []string{"-dir", root}, "not installed"},
		{"status", []string{"-dir", "relative"}, "absolute"},
		{"status", []string{"unexpected"}, "unexpected arguments"},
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
	for _, command := range []string{"login", "foreground", "start", "stop", "restart", "uninstall", "status"} {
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

func TestLoginRejectsAnotherServerAndDuplicateForeground(t *testing.T) {
	root := filepath.Join(t.TempDir(), "native")
	cred := filepath.Join(root, "pair", "credentials")
	if err := os.MkdirAll(cred, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeServiceFile(filepath.Join(root, "dc.json"), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ca.pem", "device.pem", "device.key", "pair.json"} {
		if err := writeServiceFile(filepath.Join(cred, name), []byte(`{"origin":"https://first.example","device_id":"fixture"}`)); err != nil {
			t.Fatal(err)
		}
	}
	for _, extra := range [][]string{nil, {"-foreground"}} {
		err := nativeCLI(context.Background(), "login", append([]string{"-dir", root, "-server", "https://second.example"}, extra...))
		if err == nil || !strings.Contains(err.Error(), "already paired with https://first.example") {
			t.Fatal(err)
		}
	}

	pair := filepath.Join(root, "pair")
	lock, err := lockPairedDevice(pair)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	for _, args := range [][]string{{"login", "-foreground"}, {"foreground"}} {
		if !isNativeCLICommand(args[0]) {
			t.Fatal("missing command", args)
		}
		err = nativeCLI(t.Context(), args[0], append(args[1:], "-dir", root))
		if !errors.Is(err, errDeviceLockBusy) {
			t.Fatalf("foreground bypassed device lock: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(pair, ".cloudpiercer-service")); !os.IsNotExist(err) {
		t.Fatalf("foreground touched scheduler: %v", err)
	}
}
