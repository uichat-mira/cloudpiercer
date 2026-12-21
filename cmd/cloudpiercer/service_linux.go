//go:build !android

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func systemdArg(s string) string {
	s = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "%", "%%", "\t", "\\t").Replace(s)
	return "\"" + s + "\""
}

func systemdUnit(s serviceSpec) []byte {
	return []byte(fmt.Sprintf("[Unit]\nDescription=Cloudpiercer Device\nAfter=network-online.target\n[Service]\nType=simple\nExecStart=:%s device -paired-dir %s -dc-config %s\nRestart=always\nRestartSec=10\n[Install]\nWantedBy=default.target\n", systemdArg(s.Binary), systemdArg(s.Pair), systemdArg(s.Config)))
}

func nativeService(ctx context.Context, action string, s serviceSpec) error {
	base, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(base, "systemd", "user")
	unit := s.Name + ".service"
	path := filepath.Join(dir, unit)
	run := func(args ...string) error { return nativeRun(ctx, "systemctl", append([]string{"--user"}, args...)...) }
	if _, err := nativeOutput(ctx, "systemctl", "--user", "show-environment"); err != nil {
		return errors.New("systemd user manager unavailable; a supported login session is required")
	}
	if action == "install" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := writeServiceFile(path, systemdUnit(s)); err != nil {
			return err
		}
		if err := run("daemon-reload"); err != nil {
			return err
		}
		return run("enable", "--now", unit)
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	switch action {
	case "start":
		return run("enable", "--now", unit)
	case "stop":
		return run("disable", "--now", unit)
	case "check-running":
		return run("is-active", "--quiet", unit)
	case "status":
		return run("show", unit, "-p", "ActiveState", "-p", "SubState", "-p", "UnitFileState", "-p", "MainPID")
	case "uninstall":
		if err := run("disable", "--now", unit); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		return run("daemon-reload")
	}
	return errors.New("unknown service action")
}
