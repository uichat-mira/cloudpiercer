package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func TestDeviceNames(t *testing.T) {
	b, registry := managementFixture(t)
	pin := sha256.Sum256([]byte("device-49"))
	fp := fmt.Sprintf("%x", pin)
	disconnect := func(transport.Principal) {}
	if err := b.change("win", "owner", "", fp, disconnect); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(b.path)
	slot, _ := b.slot("win")
	if slot.displayName() != "设备 win" {
		t.Fatal(slot.displayName())
	}
	info := deviceinfo.Info{Hostname: "first", OS: "windows", Arch: "amd64"}
	if err := b.report(pin, info); err != nil {
		t.Fatal(err)
	}
	if err := b.rename("win", "foreign", fp, "bad"); err == nil {
		t.Fatal("foreign rename")
	}
	slot, _ = b.slot("win")
	if slot.displayName() != "first" {
		t.Fatal(slot)
	}
	if err := b.rename("win", "owner", fp, "办公机"); err != nil {
		t.Fatal(err)
	}
	info.Hostname = "second"
	if err := b.report(pin, info); err != nil {
		t.Fatal(err)
	}
	if err := b.report(pin, deviceinfo.Info{}); err != nil {
		t.Fatal(err)
	}
	b, err := newLiveBindings(b.path, registry())
	if err != nil {
		t.Fatal(err)
	}
	slot, _ = b.slot("win")
	if slot.displayName() != "办公机" || slot.Info != info {
		t.Fatal(slot)
	}
	if err := b.rename("win", "owner", fp, ""); err != nil {
		t.Fatal(err)
	}
	slot, _ = b.slot("win")
	if slot.displayName() != "second" {
		t.Fatal(slot)
	}
	after, _ := os.ReadFile(b.path)
	if !bytes.Equal(before, after) {
		t.Fatal("credential ledger changed")
	}
	if err := b.change("win", "owner", fp, "", disconnect); err != nil {
		t.Fatal(err)
	}
	if err := b.rename("win", "owner", fp, "bad"); err == nil {
		t.Fatal("revoked rename")
	}
	if err := b.report(pin, info); err == nil {
		t.Fatal("stale control")
	}
	slot, _ = b.slot("win")
	if slot.Info != (deviceinfo.Info{}) {
		t.Fatal("revoked metadata retained")
	}
}
