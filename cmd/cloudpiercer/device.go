package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/localprovider"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func device(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("device", flag.ContinueOnError)
	addr := f.String("connect", "127.0.0.1:18443", "reverse transport address")
	wan := f.Bool("wan-trial", false, "temporary verified WAN trial")
	serverName := f.String("tls-server-name", "", "expected inner device transport certificate name (defaults to endpoint host)")
	cert := f.String("cert", "", "device certificate")
	key := f.String("key", "", "device key")
	ca := f.String("ca", "", "CA certificate")
	entry := f.String("dc-entry", "", "absolute DC entry point")
	home := f.String("home", "", "isolated absolute trial home")
	fixture := f.String("fixture", "", "absolute disposable fixture path")
	dcConfig := f.String("dc-config", "", "absolute managed DC grant configuration")
	nativeProvider := f.Bool("native-provider", nativeDeviceCandidate(), "explicit beta native operation provider candidate (requires dc-config)")
	pairedDir := f.String("paired-dir", "", "absolute directory from the pair command")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *pairedDir != "" {
		if *wan || *cert != "" || *key != "" || *ca != "" || *addr != "127.0.0.1:18443" {
			return errors.New("paired-dir excludes manual connection and credential flags")
		}
		meta, err := loadPaired(*pairedDir)
		if err != nil {
			return err
		}
		lock, err := lockPairedDevice(*pairedDir)
		if err != nil {
			return err
		}
		defer lock.Close()
		*addr = "wss://" + strings.TrimPrefix(meta.Origin, "https://") + "/device"
		*cert = filepath.Join(*pairedDir, "credentials", "device.pem")
		*key = filepath.Join(*pairedDir, "credentials", "device.key")
		*ca = filepath.Join(*pairedDir, "credentials", "ca.pem")
	}
	if !*wan && !strings.HasPrefix(*addr, "wss://") {
		if err := loopback(*addr); err != nil {
			return err
		}
	} else if *wan {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
	}
	if *nativeProvider && *dcConfig == "" {
		return errors.New("native-provider requires dc-config")
	}
	if *dcConfig != "" {
		if *entry != "" || *home != "" || *fixture != "" {
			return errors.New("choose managed dc-config or fixture pilot flags")
		}
		cfg, err := loadTLS(*cert, *key, *ca, false)
		if err != nil {
			return err
		}
		cfg.ServerName = *serverName
		d, err := transport.NewDevice(*addr, cfg)
		if err != nil {
			return err
		}
		if *nativeProvider {
			if *pairedDir != "" {
				observe := connectionObserver(*pairedDir)
				observe(false)
				d.SetControlObserver(observe)
			}
			exe, err := deviceExecutable()
			if err != nil {
				return err
			}
			return localprovider.RunDevice(ctx, d, *dcConfig, *cert, *key, *ca, exe, *pairedDir)
		}
		c, err := dc.Load(*dcConfig, *cert, *key, *ca)
		if err != nil {
			return err
		}
		return c.Run(ctx, func(generationCtx context.Context, inst *dc.Instance) error {
			return d.Run(generationCtx, inst.Provider.ServeWork)
		})
	}
	if !filepath.IsAbs(*entry) || !filepath.IsAbs(*home) || !filepath.IsAbs(*fixture) {
		return errors.New("absolute entry, isolated home and fixture required")
	}
	realHome, err := filepath.EvalSymlinks(*home)
	if err != nil {
		return err
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if realHome == userHome || realHome == "/" {
		return errors.New("use a disposable trial home, not user home")
	}
	realFile, err := filepath.EvalSymlinks(*fixture)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(realHome, realFile)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("fixture must be within isolated home")
	}
	info, err := os.Stat(realFile)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("fixture must be a regular file")
	}
	cfg, err := loadTLS(*cert, *key, *ca, false)
	if err != nil {
		return err
	}
	cmd, err := dc.Command(ctx, "node", *entry, realHome, realHome, "")
	if err != nil {
		return err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "cloudpiercer-device", Version: "0.0.1"}, nil)
	local, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, MaxLineLength: dc.ProviderLineLimit}, nil)
	if err != nil {
		return err
	}
	defer local.Close()
	provider := &gateway.Provider{Session: local, Allowed: map[string]bool{"read_file": true}, Authorize: func(name string, raw json.RawMessage) error {
		// Trial grant permits one exact file only; no URL or optional argument escape.
		var a map[string]json.RawMessage
		if err := json.Unmarshal(raw, &a); err != nil {
			return err
		}
		var requested string
		if len(a) != 1 || json.Unmarshal(a["path"], &requested) != nil || requested != *fixture {
			return errors.New("trial permits only the exact fixture path")
		}
		resolved, err := filepath.EvalSymlinks(requested)
		if err != nil || resolved != realFile {
			return errors.New("fixture changed")
		}
		return nil
	}}
	cfg.ServerName = *serverName
	d, err := transport.NewDevice(*addr, cfg)
	if err != nil {
		return err
	}
	log.Printf("connecting trial device to %s", *addr)
	return d.Run(ctx, provider.ServeWork)
}
