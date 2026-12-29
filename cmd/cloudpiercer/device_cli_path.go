package main

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
)

func cliExecutable(root string) string {
	name := "cloudpiercer"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(root, name)
}

func finishNativeLogin(root string, defaultRoot bool) error {
	if !defaultRoot {
		fmt.Printf("Custom installation: %s. Use its executable with -dir %q.\n", root, root)
		return nil
	}
	exe := cliExecutable(root)
	info, err := os.Stat(exe)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("installed CLI executable missing")
	}
	if found, err := exec.LookPath("cloudpiercer"); err == nil {
		other, e := os.Stat(found)
		if e != nil {
			return e
		}
		if !os.SameFile(info, other) {
			return fmt.Errorf("device paired; another cloudpiercer is on PATH (%s). Keep the existing client or adjust PATH explicitly; Native is at %q", found, exe)
		}
	}
	if runtime.GOOS == "android" {
		// Android may permit the Termux shell but deny Go starting a child
		// from app storage. Verify the installed Native binary without exec.
		info, err := buildinfo.ReadFile(exe)
		if err != nil || info.Path != "github.com/uichat-mira/cloudpiercer/cmd/cloudpiercer" || !hasNativeBuildTag(info.Settings) {
			return errors.New("installed Termux executable is not a Native CLI; use the verified installer in foreground mode")
		}
	} else {
		out, err := nativeOutput(context.Background(), exe, "help")
		if err != nil || !strings.Contains(out, "Cloudpiercer Native") {
			return errors.New("the portable executable does not expose the Native CLI; use a verified new candidate and the explicit upgrade path")
		}
	}
	if err := registerUserCLIPath(root); err != nil {
		return fmt.Errorf("device paired; PATH registration failed: %w; add %q to your user PATH", err, root)
	}
	if runtime.GOOS == "android" {
		if _, err := exec.LookPath("cloudpiercer"); err != nil {
			return fmt.Errorf("device paired; add %q to PATH or run %q status", filepath.Join(os.Getenv("PREFIX"), "bin"), exe)
		}
		fmt.Println("CLI installed. Run cloudpiercer status in this terminal.")
	} else {
		fmt.Println("CLI installed. Open a new terminal and run cloudpiercer status.")
	}
	return nil
}

func pathContains(list, dir string) bool {
	for _, p := range filepath.SplitList(list) {
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if p == dir || runtime.GOOS == "windows" && strings.EqualFold(p, dir) {
			return true
		}
	}
	return false
}

func hasNativeBuildTag(settings []debug.BuildSetting) bool {
	for _, item := range settings {
		if item.Key == "-tags" {
			for _, tag := range strings.Split(item.Value, ",") {
				if tag == "cloudpiercer_native" {
					return true
				}
			}
		}
	}
	return false
}
