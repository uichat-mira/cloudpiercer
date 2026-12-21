package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// Termux provides runit instead of systemd. Reuse its service lifecycle.
func nativeService(ctx context.Context, action string, s serviceSpec) error {
	prefix := os.Getenv("PREFIX")
	if !filepath.IsAbs(prefix) {
		return errors.New("Termux PREFIX not set")
	}
	sv := filepath.Join(prefix, "bin", "sv")
	if _, err := os.Stat(sv); err != nil {
		return errors.New("Termux service support requires pkg install termux-services")
	}
	dir := filepath.Join(prefix, "var", "service", s.Name)
	down := filepath.Join(dir, "down")
	run := func(args ...string) error { return nativeRun(ctx, sv, append(args, dir)...) }
	if action == "install" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		// Keep it disabled until the complete executable script is ready.
		if err := os.WriteFile(down, nil, 0600); err != nil {
			return err
		}
		script := "#!" + filepath.Join(prefix, "bin", "sh") + "\nexec " + shellQuote(s.Binary) + " device -paired-dir " + shellQuote(s.Pair) + " -dc-config " + shellQuote(s.Config) + "\n"
		path := filepath.Join(dir, "run")
		if err := os.WriteFile(path, []byte(script), 0700); err != nil {
			return err
		}
		action = "start"
	}
	if _, err := os.Stat(filepath.Join(dir, "run")); err != nil {
		return err
	}
	switch action {
	case "start":
		// runsvdir discovers new directories asynchronously. Wait for the
		// supervisor before enabling the service or issuing sv up.
		ready, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		for {
			if _, err := nativeOutput(ready, sv, "status", dir); err == nil {
				break
			}
			select {
			case <-ready.Done():
				return errors.New("Termux runit supervisor not ready; start termux-services")
			case <-time.After(250 * time.Millisecond):
			}
		}
		if err := os.Remove(down); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return run("-w", "20", "up")
	case "stop":
		if err := os.WriteFile(down, nil, 0600); err != nil {
			return err
		}
		return run("-w", "20", "down")
	case "check-running":
		return run("check")
	case "status":
		return run("status")
	case "uninstall":
		if err := os.WriteFile(down, nil, 0600); err != nil {
			return err
		}
		if err := run("-w", "20", "down"); err != nil {
			return err
		}
		if err := run("exit"); err != nil {
			return err
		}
		return os.RemoveAll(dir)
	}
	return errors.New("unknown service action")
}
