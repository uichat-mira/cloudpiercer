package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/localprovider"
)

// Set by the explicit beta package build only. The normal Server and legacy
// Device builds retain their existing defaults.
var deviceProvider = "dc"

func nativeDeviceCandidate() bool { return deviceProvider == "native" }

// Validate the existing grant and prepared provider without starting DC or pairing.
func deviceCheck(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("device-check", flag.ContinueOnError)
	config := f.String("dc-config", "", "absolute managed DC configuration")
	paired := f.String("paired-dir", "", "optional existing absolute pairing directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || !filepath.IsAbs(*config) {
		return errors.New("absolute dc-config required")
	}
	var protected []string
	if *paired != "" {
		if _, err := loadPaired(*paired); err != nil {
			return fmt.Errorf("pairing: %w", err)
		}
		for _, name := range []string{"device.pem", "device.key", "ca.pem", "pair.json"} {
			protected = append(protected, filepath.Join(*paired, "credentials", name))
		}
		if _, err := loadTLS(protected[0], protected[1], protected[2], false); err != nil {
			return fmt.Errorf("pairing credentials: %w", err)
		}
	}
	if nativeDeviceCandidate() {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if err := localprovider.CheckDevice(*config, append(protected, exe, *paired)...); err != nil {
			return err
		}
		fmt.Printf("DEVICE_CHECK_OK platform=%s/%s provider=native paired=%t\n", runtime.GOOS, runtime.GOARCH, *paired != "")
		return nil
	}
	c, err := dc.Load(*config, protected...)
	if err != nil {
		return fmt.Errorf("local DC configuration: %w", err)
	}
	if err := c.CheckNode(ctx); err != nil {
		return err
	}
	// Construct the runtime command to reuse the pinned entry hash check.
	if _, err := dc.Command(ctx, c.Node, c.Entry, c.StateDir, c.WorkingDirectory, c.ExecutionPath); err != nil {
		return err
	}
	fmt.Printf("DEVICE_CHECK_OK platform=%s/%s provider=%s node=%q paired=%t\n", runtime.GOOS, runtime.GOARCH, dc.Version, c.Node, *paired != "")
	return nil
}

func buildIdentity() (revision, modified string) {
	revision, modified = "unknown", "unknown"
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				revision = setting.Value
			case "vcs.modified":
				modified = setting.Value
			}
		}
	}
	return revision, modified
}

func version(args []string) error {
	if len(args) != 0 {
		return errors.New("version takes no arguments")
	}
	revision, modified := buildIdentity()
	fmt.Printf("cloudpiercer revision=%s modified=%s platform=%s/%s dc=%s provider=%s\n", revision, modified, runtime.GOOS, runtime.GOARCH, dc.Version, deviceProvider)
	return nil
}
