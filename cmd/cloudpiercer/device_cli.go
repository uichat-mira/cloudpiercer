package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

const nativeHelp = `Cloudpiercer Native

Usage: cloudpiercer <command> [-dir PATH]

  login       Install and pair with your server [-server URL] [-workspace PATH] [-foreground]
  foreground  Connect an existing Native pairing in this terminal (Ctrl+C stops)
  status      Show local service and connection information
  start       Start the paired device
  stop        Stop the paired device
  restart     Restart the paired device
  update      Install a pinned release or restore a snapshot (update -h)
  uninstall   Remove the managed service; retain pairing for recovery
  version     Show build identity
  help        Show this help

The default directory is your user configuration directory / Cloudpiercer.
Web manages account and grants; this CLI manages your local device.
`

func isNativeCLICommand(command string) bool {
	switch command {
	case "login", "foreground", "status", "start", "stop", "restart", "uninstall", "help", "-h", "--help":
		return true
	}
	return false
}

func defaultDeviceRoot() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Cloudpiercer"), nil
}

func nativeCLIRoot(dir string) (string, error) {
	if dir == "" {
		return defaultDeviceRoot()
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("installation directory must be absolute")
	}
	return filepath.Clean(dir), nil
}

// Keep the current first-install layout. An explicit native command must
// never reinterpret a Classic configuration or create a second identity.
func nativeCLIConfig(root string) (string, error) {
	if err := checkPrivatePath(root); err != nil {
		return "", err
	}
	config := filepath.Join(root, "dc.json")
	if err := checkPrivatePath(config); err != nil {
		return "", err
	}
	data, err := os.ReadFile(config)
	if err != nil {
		return "", err
	}
	var provider struct {
		Node  string `json:"node"`
		Entry string `json:"entry"`
	}
	if len(data) > 1<<20 || json.Unmarshal(data, &provider) != nil {
		return "", errors.New("invalid installation configuration")
	}
	if provider.Node != "" || provider.Entry != "" {
		return "", errors.New("Classic installation detected; use its existing commands or explicitly migrate with update -channel native -migrate")
	}
	return config, nil
}

func nativeCLI(ctx context.Context, command string, args []string) error {
	if command == "help" || command == "-h" || command == "--help" {
		if len(args) != 0 {
			return errors.New("help takes no arguments")
		}
		fmt.Print(nativeHelp)
		return nil
	}
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	dir := f.String("dir", "", "absolute installation directory (default: user configuration/Cloudpiercer)")
	var server, scope string
	foreground := command == "foreground"
	if command == "login" {
		f.StringVar(&server, "server", "", "HTTPS server (must match an existing pairing)")
		f.BoolVar(&foreground, "foreground", false, "pair if needed and connect in this terminal without starting a service")
		f.StringVar(&scope, "workspace", "", "first install: restrict file access to one directory")
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	root, err := nativeCLIRoot(*dir)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		switch command {
		case "login":
			if err := setupInstallation(ctx, []string{"-dir", root, "-server", server, "-workspace", scope}, foreground); err != nil {
				return err
			}
			if err := finishNativeLogin(root, *dir == ""); err != nil {
				return err
			}
			if !foreground {
				return nil
			}
			// Run the current verified executable, even on hosts where
			// starting a second copy from app storage is not permitted.
			return runForeground(ctx, root)
		case "status":
			fmt.Println("Not installed. Run cloudpiercer login.")
			return nil
		default:
			return errors.New("not installed; run cloudpiercer login")
		}
	} else if err != nil {
		return err
	}
	if scope != "" {
		return errors.New("workspace applies only on first install")
	}
	config, err := nativeCLIConfig(root)
	if err != nil {
		return err
	}
	pair := filepath.Join(root, "pair")
	if err := checkPrivatePair(pair); err != nil {
		return fmt.Errorf("existing installation has incomplete pairing; inspect it before retrying: %w", err)
	}
	meta, err := loadPaired(pair)
	if err != nil {
		return err
	}
	if server != "" && server != meta.Origin {
		return fmt.Errorf("already paired with %s; cannot switch to %s. Use login -dir with a new absolute directory for a separate installation", meta.Origin, server)
	}
	if foreground {
		fmt.Printf("Device: %s\nServer: %s\nUsing the existing pairing and grant.\n", meta.DeviceID, meta.Origin)
		return runForeground(ctx, root)
	}
	run := func(action string, extra ...string) error {
		return deviceService(ctx, append([]string{action, "-paired-dir", pair}, extra...))
	}
	manifest := filepath.Join(pair, ".cloudpiercer-service", "service.json")
	_, err = os.Lstat(manifest)
	if os.IsNotExist(err) {
		switch command {
		case "login":
			// Explicit login can restore an uninstalled service using the
			// same paired identity; it must not request a new pairing.
			if err := run("install", "-dc-config", config); err != nil {
				return err
			}
			return finishNativeLogin(root, *dir == "")
		case "status":
			fmt.Printf("Device: %s\nServer: %s\nService: not installed\n%s\n", meta.DeviceID, meta.Origin, connectionSummary(pair))
			return nil
		case "uninstall":
			fmt.Println("Managed service is already uninstalled; pairing retained.")
			return nil
		default:
			return errors.New("managed service not installed; run cloudpiercer login to reuse the existing pairing")
		}
	} else if err != nil {
		return err
	}
	// Only the configuration created by this installation may be managed by
	// its short commands. Custom low-level service configurations remain
	// available through device-service.
	if err := checkPrivatePath(manifest); err != nil {
		return err
	}
	data, err := os.ReadFile(manifest)
	if err != nil {
		return err
	}
	var m struct{ Config string }
	if len(data) > 8192 || json.Unmarshal(data, &m) != nil {
		return errors.New("invalid service manifest")
	}
	actual, err := filepath.EvalSymlinks(m.Config)
	if err != nil {
		return err
	}
	expected, err := filepath.EvalSymlinks(config)
	if err != nil {
		return err
	}
	if actual != expected {
		return errors.New("service uses a different configuration; use device-service explicitly")
	}
	switch command {
	case "login", "status":
		fmt.Printf("Device: %s\nServer: %s\n", meta.DeviceID, meta.Origin)
		if command == "login" {
			fmt.Println("Already paired; existing identity retained.")
		}
		if err := run("status"); err != nil {
			fmt.Println(connectionSummary(pair))
			return err
		}
		fmt.Println(connectionSummary(pair))
		if command == "login" {
			return finishNativeLogin(root, *dir == "")
		}
		return nil
	case "restart":
		if err := run("stop"); err != nil {
			return err
		}
		return run("start")
	case "start", "stop":
		return run(command)
	case "uninstall":
		if err := run(command); err != nil {
			return err
		}
		fmt.Println("Managed service removed; local pairing retained. Revoke access separately in the server web console.")
		return nil
	default:
		return errors.New("unknown native command")
	}
}

func runForeground(ctx context.Context, root string) error {
	fmt.Println("前台连接中，保留此终端。Ctrl+C 停止。连接状态请在设备页确认。")
	return device(ctx, []string{"-paired-dir", filepath.Join(root, "pair"), "-dc-config", filepath.Join(root, "dc.json")})
}
