package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMacBundleMigration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root, err := defaultDeviceRoot()
	if err != nil {
		t.Fatal(err)
	}
	pair := filepath.Join(root, "pair")
	dir := filepath.Join(pair, ".cloudpiercer-service")
	s := serviceSpec{Name: "test.cloudpiercer", Pair: pair, Binary: filepath.Join(dir, "cloudpiercer")}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(os.MkdirAll(dir, 0700))
	exe, err := os.Executable()
	check(err)
	check(copyExecutable(exe, s.Binary))
	path := filepath.Join(home, "agent.plist")
	check(writeServiceFile(path, launchAgent(s)))
	ctx := context.Background()
	check(prepareMacAgent(ctx, s, path, home, false))
	check(prepareMacAgent(ctx, s, path, home, false))
	app := macBundle(s)
	link := macShortcut(s, home)
	target, err := os.Readlink(link)
	check(err)
	if target != app {
		t.Fatal(target)
	}
	data, err := os.ReadFile(path)
	check(err)
	if !bytes.Contains(data, []byte(filepath.Join(app, "Contents", "MacOS", "cloudpiercer"))) {
		t.Fatal("wrong LaunchAgent executable")
	}
	check(nativeRun(ctx, "/usr/bin/plutil", "-lint", path, filepath.Join(app, "Contents", "Info.plist")))
	check(nativeRun(ctx, "/usr/bin/codesign", "--verify", "--strict", app))
	out, err := nativeOutput(ctx, "/usr/bin/sips", "-g", "pixelWidth", filepath.Join(app, "Contents", "Resources", "Cloudpiercer.icns"))
	check(err)
	if !strings.Contains(out, "pixelWidth: 512") {
		t.Fatal(out)
	}
	check(removeMacShortcut(s, home))
	check(os.Mkdir(link, 0700))
	check(prepareMacAgent(ctx, s, path, home, false))
	check(removeMacShortcut(s, home))
	if _, err := os.Stat(link); err != nil {
		t.Fatal("unrelated application removed")
	}
	check(os.WriteFile(path, []byte("custom"), 0600))
	if prepareMacAgent(ctx, s, path, home, false) == nil {
		t.Fatal("unexpected agent overwritten")
	}
}
