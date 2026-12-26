//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func registerUserCLIPath(root string) error {
	if runtime.GOOS == "android" {
		return linkTermuxCLI(root)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	profiles, line, err := cliShellProfiles(home, os.Getenv("SHELL"), os.Getenv("ZDOTDIR"), os.Getenv("XDG_CONFIG_HOME"), root)
	if err != nil {
		return err
	}
	for _, profile := range profiles {
		if err := appendCLIProfile(profile, line); err != nil {
			return err
		}
	}
	return nil
}

func cliShellProfiles(home, shell, zdot, xdg, root string) ([]string, string, error) {
	if strings.ContainsAny(root, ":\r\n") {
		return nil, "", errors.New("installation path cannot be represented in PATH")
	}
	quote := "'" + strings.ReplaceAll(root, "'", "'\"'\"'") + "'"
	line := "case \":$PATH:\" in *:" + quote + ":*) ;; *) export PATH=\"$PATH\":" + quote + " ;; esac"
	switch filepath.Base(shell) {
	case "zsh":
		if zdot == "" {
			zdot = home
		}
		if !filepath.IsAbs(zdot) {
			return nil, "", errors.New("ZDOTDIR must be absolute")
		}
		return []string{filepath.Join(zdot, ".zshrc")}, line, nil
	case "bash":
		login := filepath.Join(home, ".profile")
		for _, name := range []string{".bash_profile", ".bash_login"} {
			candidate := filepath.Join(home, name)
			if _, err := os.Stat(candidate); err == nil {
				login = candidate
				break
			} else if !os.IsNotExist(err) {
				return nil, "", err
			}
		}
		return []string{login, filepath.Join(home, ".bashrc")}, line, nil
	case "sh", "dash", "":
		return []string{filepath.Join(home, ".profile")}, line, nil
	case "fish":
		if xdg == "" {
			xdg = filepath.Join(home, ".config")
		}
		if !filepath.IsAbs(xdg) {
			return nil, "", errors.New("XDG_CONFIG_HOME must be absolute")
		}
		fishQuote := "'" + strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(root) + "'"
		return []string{filepath.Join(xdg, "fish", "conf.d", "cloudpiercer.fish")}, "fish_add_path --path --append " + fishQuote, nil
	default:
		return nil, "", fmt.Errorf("unsupported login shell %q", shell)
	}
}

func appendCLIProfile(path, line string) error {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, existing := range strings.Split(string(data), "\n") {
		if existing == line {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("\n# Cloudpiercer Native CLI\n" + line + "\n")
	return err
}

func linkTermuxCLI(root string) error {
	// Termux already puts PREFIX/bin on PATH, including in the installing shell.
	prefix := os.Getenv("PREFIX")
	if !filepath.IsAbs(prefix) {
		return errors.New("Termux PREFIX not set or not absolute")
	}
	link := filepath.Join(prefix, "bin", "cloudpiercer")
	exe := cliExecutable(root)
	if err := os.Symlink(exe, link); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		if target, e := os.Readlink(link); e != nil || target != exe {
			return fmt.Errorf("another command exists at %s", link)
		}
	}
	return nil
}
