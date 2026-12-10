package gateway

import (
	"context"
	"crypto/rand"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Every upstream request gets its own token, even if independent clients
// use the same JSON-RPC request ID and progress token.
func (p *Provider) registerProgress(fn func(*mcp.ProgressNotificationParams)) (string, func()) {
	token := rand.Text()
	p.progressMu.Lock()
	if p.progress == nil {
		p.progress = make(map[string]func(*mcp.ProgressNotificationParams))
	}
	p.progress[token] = fn
	p.progressMu.Unlock()
	return token, func() { p.progressMu.Lock(); delete(p.progress, token); p.progressMu.Unlock() }
}
func (p *Provider) OnProgress(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
	if req == nil || req.Params == nil {
		return
	}
	token, ok := req.Params.ProgressToken.(string)
	if !ok {
		return
	}
	p.progressMu.Lock()
	fn := p.progress[token]
	p.progressMu.Unlock()
	if fn != nil {
		// Do not forward arbitrary upstream metadata across the consumer boundary.
		fn(&mcp.ProgressNotificationParams{Progress: req.Params.Progress, Total: req.Params.Total, Message: req.Params.Message})
	}
}
