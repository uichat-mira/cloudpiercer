package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func plistEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func launchAgent(s serviceSpec) []byte {
	args := []string{s.Binary, "device", "-paired-dir", s.Pair, "-dc-config", s.Config}
	var items strings.Builder
	for _, arg := range args {
		fmt.Fprintf(&items, "<string>%s</string>", plistEscape(arg))
	}
	return []byte(fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<plist version=\"1.0\"><dict><key>Label</key><string>%s</string><key>ProgramArguments</key><array>%s</array><key>RunAtLoad</key><true/><key>KeepAlive</key><true/><key>ThrottleInterval</key><integer>10</integer><key>StandardErrorPath</key><string>%s</string></dict></plist>\n", s.Name, items.String(), plistEscape(filepath.Join(s.Pair, ".cloudpiercer-service", "stderr.log"))))
}

func nativeService(ctx context.Context, action string, s serviceSpec) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "Library", "LaunchAgents")
	path := filepath.Join(dir, s.Name+".plist")
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	target := domain + "/" + s.Name
	if _, err := nativeOutput(ctx, "/bin/launchctl", "print", domain); err != nil {
		return errors.New("a logged-in macOS GUI session is required")
	}
	loaded := func() bool {
		_, err := nativeOutput(ctx, "/bin/launchctl", "print", target)
		return err == nil
	}
	start := func() error {
		if !loaded() {
			if err := prepareMacAgent(ctx, s, path, home, action == "install"); err != nil {
				return err
			}
		}
		if err := nativeRun(ctx, "/bin/launchctl", "enable", target); err != nil {
			return err
		}
		if loaded() {
			return nil
		}
		return nativeRun(ctx, "/bin/launchctl", "bootstrap", domain, path)
	}
	stop := func() error {
		if err := nativeRun(ctx, "/bin/launchctl", "disable", target); err != nil {
			return err
		}
		if loaded() {
			if err := nativeRun(ctx, "/bin/launchctl", "bootout", target); err != nil {
				return err
			}
		}
		deadline := time.Now().Add(15 * time.Second)
		for loaded() {
			if time.Now().After(deadline) {
				return errors.New("LaunchAgent did not unload")
			}
			time.Sleep(250 * time.Millisecond)
		}
		return nil
	}
	if action == "install" {
		if loaded() {
			return errors.New("service already loaded")
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := start(); err != nil {
			return fmt.Errorf("macOS service installation failed: %w", err)
		}
		fmt.Println("DEVICE_SERVICE_REGISTERED", s.Name)
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	switch action {
	case "start":
		return start()
	case "stop":
		return stop()
	case "check-running":
		out, err := nativeOutput(ctx, "/bin/launchctl", "print", target)
		if err != nil {
			return err
		}
		if !strings.Contains(out, "\n\tstate = running\n") {
			return errors.New("LaunchAgent not running")
		}
		return nil
	case "status":
		if !loaded() {
			fmt.Println("DEVICE_SERVICE_STOPPED", s.Name)
			return nil
		}
		out, err := nativeOutput(ctx, "/bin/launchctl", "print", target)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "state = running") || strings.HasPrefix(line, "state = waiting") || strings.HasPrefix(line, "pid =") || strings.HasPrefix(line, "last exit code =") {
				fmt.Println(line)
			}
		}
		return nil
	case "uninstall":
		if err := stop(); err != nil {
			return err
		}
		if err := removeMacShortcut(s, home); err != nil {
			return err
		}
		return os.Remove(path)
	}
	return errors.New("unknown service action")
}

func prepareMacAgent(ctx context.Context, s serviceSpec, path, home string, install bool) error {
	bundled := s
	bundled.Binary = filepath.Join(macBundle(s), "Contents", "MacOS", "cloudpiercer")
	want := launchAgent(bundled)
	migrate := false
	if !install {
		old, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		migrate = !bytes.Equal(old, want)
		if migrate && !bytes.Equal(old, launchAgent(s)) {
			return errors.New("unexpected LaunchAgent configuration; refusing to overwrite")
		}
	}
	if err := ensureMacBundle(ctx, s); err != nil {
		return err
	}
	if install {
		if err := writeServiceFile(path, want); err != nil {
			return err
		}
	} else if migrate {
		if err := replaceAgentFile(path, want); err != nil {
			return err
		}
	}
	if err := installMacShortcut(s, home); err != nil {
		fmt.Fprintln(os.Stderr, "Finder shortcut unavailable:", err)
	}
	return nil
}

func replaceAgentFile(path string, want []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".cloudpiercer-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(want)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
