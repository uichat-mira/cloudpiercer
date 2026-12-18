//go:build linux || darwin || windows

package localprovider

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
	"github.com/uichat-mira/cloudpiercer/internal/localprocess"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

// CheckDevice prepares the same grant and catalog as RunDevice without connecting.
func CheckDevice(configPath string, protected ...string) (err error) {
	g, err := dcgrant.PrepareDevice(configPath, protected...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, g.Close()) }()
	var terminal *terminalOperations
	if g.HostExecution {
		terminal = &terminalOperations{sessions: localprocess.NewSessions(), dir: g.ExecutionDir, env: g.ExecutionEnv}
	}
	_, err = newServerWithTerminal(g, terminal)
	return err
}

// RunDevice connects the existing Device to a single in-process provider
// generation. This is an explicit beta candidate, never a fallback from DC.
// A transport reconnect preserves the provider; a failed SDK session ends
// this candidate rather than replaying an uncertain operation.
func RunDevice(ctx context.Context, d *transport.Device, configPath string, protected ...string) (err error) {
	if os.Geteuid() == 0 {
		return errors.New("run native Device as a normal OS user, not root")
	}
	g, err := dcgrant.PrepareDevice(configPath, protected...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, g.Close()) }()
	var terminal *terminalOperations
	if g.HostExecution {
		terminal = &terminalOperations{sessions: localprocess.NewSessions(), dir: g.ExecutionDir, env: g.ExecutionEnv}
		defer func() {
			cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			err = errors.Join(err, terminal.sessions.Close(cleanup))
		}()
	}
	s, err := newServerWithTerminal(g, terminal)
	if err != nil {
		return fmt.Errorf("native catalog: %w", err)
	}
	p := &gateway.Provider{Generation: rand.Text(), Allowed: make(map[string]bool, len(g.Tools))}
	if terminal != nil {
		p.RetainedProcessIDs = terminal.sessions.RetainedIDs
	}
	for _, name := range g.Tools {
		p.Allowed[name] = true
	}
	cs, closePair, err := connectWithOptions(ctx, s, &mcp.ClientOptions{ProgressNotificationHandler: p.OnProgress})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closePair()) }()
	p.Session = cs
	if err := p.CheckCatalog(ctx); err != nil {
		return err
	}
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	transportDone := make(chan error, 1)
	upstreamDone := make(chan error, 1)
	go func() { transportDone <- d.Run(life, p.ServeWork) }()
	go func() { upstreamDone <- cs.Wait() }()
	select {
	case err = <-transportDone:
		cancel()
		return err
	case err = <-upstreamDone:
		cancel()
		<-transportDone
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			err = errors.New("native provider session closed")
		}
		return err
	}
}
