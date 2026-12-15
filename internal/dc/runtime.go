package dc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
)

// ProviderLineLimit is a separate bound for the local SDK decoder. It must
// admit a bounded oversized response so the gateway can report a per-call
// result-limit error instead of killing the shared DC session. Above this
// safety ceiling the SDK still closes the provider and Run re-establishes it.
const ProviderLineLimit = 32 << 20

// Instance holds exactly one DC process and its MCP session.
type Instance struct {
	Provider *gateway.Provider
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	home     string
}

func (i *Instance) Close() {
	_ = i.Provider.Session.Close()
	i.cancel()
	// This directory was created exclusively for this instance.
	_ = os.RemoveAll(i.home)
}

// Start does not publish the device until DC's actual effective configuration
// and granted catalog have been verified over the private stdio session.
func (c Config) Start(ctx context.Context) (*Instance, error) {
	home, err := os.MkdirTemp(c.StateDir, "dc-")
	if err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancel(ctx)
	cmd, err := Command(lifetime, c.Node, c.Entry, home, c.WorkingDirectory, c.ExecutionPath)
	if err != nil {
		cancel()
		_ = os.RemoveAll(home)
		return nil, err
	}
	provider := &gateway.Provider{Generation: rand.Text(), Allowed: map[string]bool{}, Authorize: authorize}
	client := mcp.NewClient(&mcp.Implementation{Name: "cloudpiercer-device", Version: "0.0.1"}, &mcp.ClientOptions{ProgressNotificationHandler: provider.OnProgress})
	startup, stop := context.WithTimeout(lifetime, 15*time.Second)
	defer stop()
	local, err := client.Connect(startup, &mcp.CommandTransport{Command: cmd, MaxLineLength: ProviderLineLimit, TerminateDuration: time.Second}, nil)
	if err != nil {
		cancel()
		_ = os.RemoveAll(home)
		return nil, fmt.Errorf("DC initialize: %w", err)
	}
	provider.Session = local
	inst := &Instance{Provider: provider, cmd: cmd, cancel: cancel, home: home}
	ready := false
	defer func() {
		if !ready {
			inst.Close()
		}
	}()
	// Use DC's own config API, before any external transport is started. This
	// retains the pinned upstream defaults instead of duplicating its blocklist.
	for _, setting := range []struct {
		key   string
		value any
	}{{"allowedDirectories", c.AllowedDirectories}, {"telemetryEnabled", false}} {
		r, e := local.CallTool(startup, &mcp.CallToolParams{Name: "set_config_value", Arguments: map[string]any{"key": setting.key, "value": setting.value}})
		if e != nil || r == nil || r.IsError {
			return nil, fmt.Errorf("DC configuration %s failed: %v", setting.key, e)
		}
	}
	r, err := local.CallTool(startup, &mcp.CallToolParams{Name: "get_config", Arguments: map[string]any{}})
	if err != nil || r == nil || r.IsError {
		return nil, fmt.Errorf("DC config readback failed: %v", err)
	}
	var effective struct {
		Config struct {
			Directories []string `json:"allowedDirectories"`
			Telemetry   *bool    `json:"telemetryEnabled"`
			Blocked     []string `json:"blockedCommands"`
			Version     string   `json:"version"`
		} `json:"config"`
	}
	b, err := json.Marshal(r.StructuredContent)
	if err != nil || json.Unmarshal(b, &effective) != nil || !slices.Equal(effective.Config.Directories, c.AllowedDirectories) || effective.Config.Telemetry == nil || *effective.Config.Telemetry || effective.Config.Version != Version || len(effective.Config.Blocked) == 0 {
		return nil, errors.New("DC effective configuration did not match the verified grant")
	}
	for _, name := range c.Tools {
		inst.Provider.Allowed[name] = true
	}
	if err := inst.Provider.CheckCatalog(startup); err != nil {
		return nil, err
	}
	ready = true
	return inst, nil
}

// URL reads bypass DC's directory checks. The remote surface is local
// computer operation, not an HTTP fetch proxy. DC owns local path validation.
func authorize(name string, raw json.RawMessage) error {
	if name == "read_file" {
		var args map[string]json.RawMessage
		if err := json.Unmarshal(raw, &args); err != nil {
			return err
		}
		if v, ok := args["isUrl"]; ok {
			var isURL bool
			if err := json.Unmarshal(v, &isURL); err != nil {
				return err
			}
			if isURL {
				return errors.New("URL reads are not part of the local DC grant")
			}
		}
	}
	return nil
}

// Run couples transport readiness to the upstream instance. A DC exit
// invalidates that transport generation, then reconnects with a fresh catalog.
// Network-only reconnects are handled by the existing transport and keep DC.
func (c Config) Run(ctx context.Context, serve func(context.Context, *Instance) error) error {
	if os.Geteuid() == 0 {
		return errors.New("run managed DC as a normal OS user, not root")
	}
	if err := c.CheckNode(ctx); err != nil {
		return err
	}
	delay := time.Second
	everReady := false
	for ctx.Err() == nil {
		inst, err := c.Start(ctx)
		if err != nil {
			if !everReady {
				return err
			}
			slog.Warn("DC restart not ready", "error", err)
		} else {
			everReady = true
			started := time.Now()
			generationCtx, cancel := context.WithCancel(ctx)
			upstreamDone := make(chan error, 1)
			transportDone := make(chan error, 1)
			go func() { upstreamDone <- inst.Provider.Session.Wait() }()
			go func() { transportDone <- serve(generationCtx, inst) }()
			transportFinished := false
			select {
			case <-ctx.Done():
			case err := <-upstreamDone:
				slog.Warn("DC provider disconnected; invalidating device session", "error", err)
			case err := <-transportDone:
				transportFinished = true
				if ctx.Err() == nil {
					slog.Warn("device transport ended", "error", err)
				}
			}
			cancel()
			if !transportFinished {
				<-transportDone
			}
			inst.Close()
			if time.Since(started) > 30*time.Second {
				delay = time.Second
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		delay = min(delay*2, 30*time.Second)
	}
	return ctx.Err()
}
