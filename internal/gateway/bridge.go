// Package gateway bridges an explicitly authorized subset of a local MCP provider.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

const timeout = 30 * time.Second

type request struct {
	Method     string          `json:"method"`
	Name       string          `json:"name,omitempty"`
	Arguments  json.RawMessage `json:"arguments,omitempty"`
	Generation string          `json:"provider_generation,omitempty"`
}
type response struct {
	Tools      []*mcp.Tool         `json:"tools,omitempty"`
	Result     *mcp.CallToolResult `json:"result,omitempty"`
	Error      string              `json:"error,omitempty"`
	Generation string              `json:"provider_generation,omitempty"`
}

// Provider uses one existing stdio MCP session. Allowed is an immutable,
// explicit local grant. An empty grant exposes no tools.
type Provider struct {
	Session    *mcp.ClientSession
	Generation string
	Allowed    map[string]bool
	Authorize  func(string, json.RawMessage) error
}

// catalog always reads the live upstream schemas; grants are immutable.
func (p *Provider) catalog(ctx context.Context) ([]*mcp.Tool, error) {
	tools := make([]*mcp.Tool, 0, len(p.Allowed))
	seen := make(map[string]bool)
	cursor := ""
	for range 32 {
		r, err := p.Session.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, err
		}
		for _, tool := range r.Tools {
			if tool == nil {
				return nil, errors.New("invalid provider catalog")
			}
			if p.Allowed[tool.Name] {
				if seen[tool.Name] || tool.InputSchema == nil {
					return nil, errors.New("invalid or duplicate granted tool")
				}
				seen[tool.Name] = true
				tools = append(tools, tool)
			}
		}
		if r.NextCursor == "" {
			return tools, nil
		}
		if r.NextCursor == cursor {
			return nil, errors.New("provider catalog cursor did not advance")
		}
		cursor = r.NextCursor
	}
	return nil, errors.New("provider catalog exceeds page limit")
}

func (p *Provider) CheckCatalog(ctx context.Context) error {
	tools, err := p.catalog(ctx)
	if err != nil {
		return err
	}
	if len(tools) != len(p.Allowed) {
		return errors.New("DC catalog missing a granted tool")
	}
	return nil
}

func handleTool(name string) bool {
	switch name {
	case "read_process_output", "interact_with_process", "force_terminate", "get_more_search_results", "stop_search":
		return true
	}
	return false
}

func handleResult(name string) bool {
	switch name {
	case "start_process", "start_search", "list_sessions", "list_searches":
		return true
	}
	return handleTool(name)
}

func (p *Provider) handle(ctx context.Context, q request) response {
	switch q.Method {
	case "list":
		tools, err := p.catalog(ctx)
		if err != nil {
			return response{Error: err.Error()}
		}
		return response{Tools: tools, Generation: p.Generation}
	case "call":
		if !p.Allowed[q.Name] {
			return response{Error: "tool not authorized"}
		}
		if p.Generation != "" {
			if (handleTool(q.Name) || q.Generation != "") && q.Generation != p.Generation {
				return response{Error: "missing or stale provider generation; obtain a new handle"}
			}
		} else if q.Generation != "" {
			return response{Error: "provider generation unavailable"}
		}
		if p.Authorize != nil {
			if err := p.Authorize(q.Name, q.Arguments); err != nil {
				return response{Error: err.Error()}
			}
		}
		r, err := p.Session.CallTool(ctx, &mcp.CallToolParams{Name: q.Name, Arguments: q.Arguments})
		if err != nil {
			return response{Error: err.Error()}
		}
		if r == nil {
			return response{Error: "missing provider result"}
		}
		if p.Generation != "" && !r.IsError && handleResult(q.Name) {
			if r.Meta == nil {
				r.Meta = mcp.Meta{}
			}
			r.Meta["cloudpiercer/provider_generation"] = p.Generation
			r.Content = append(r.Content, &mcp.TextContent{Text: "Cloudpiercer provider_generation: " + p.Generation + " — retain with this handle for subsequent calls."})
		}
		return response{Result: r}
	default:
		return response{Error: "unsupported operation"}
	}
}

// ServeWork handles one bounded request. The work stream is owned by Device.
func (p *Provider) ServeWork(ctx context.Context, c net.Conn) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_ = c.SetDeadline(time.Now().Add(timeout))
	raw, err := transport.ReadFrame(c, transport.MaxFrameSize)
	if err != nil {
		return
	}
	var q request
	if err := json.Unmarshal(raw, &q); err != nil {
		return
	}
	r := p.handle(ctx, q)
	b, err := json.Marshal(r)
	if err != nil {
		return
	}
	if len(b) > transport.MaxFrameSize {
		b = []byte(`{"error":"provider response exceeds frame limit"}`)
	}
	_ = transport.WriteFrame(c, b, transport.MaxFrameSize)
}

type OpenFunc func(context.Context) (net.Conn, error)

func exchange(ctx context.Context, open OpenFunc, q request) (response, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var r response
	c, err := open(ctx)
	if err != nil {
		return r, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err := c.SetDeadline(deadline); err != nil {
		return r, err
	}
	b, err := json.Marshal(q)
	if err != nil {
		return r, err
	}
	if err := transport.WriteFrame(c, b, transport.MaxFrameSize); err != nil {
		return r, err
	}
	b, err = transport.ReadFrame(c, transport.MaxFrameSize)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, err
	}
	if r.Error != "" {
		return r, errors.New(r.Error)
	}
	return r, nil
}

// New creates an SDK server from the granted provider catalog. The caller
// must authorize the MCP consumer before serving it. This snapshot is scoped
// to one selected device; no user or device discovery is implied.
func New(ctx context.Context, open OpenFunc) (*mcp.Server, error) {
	r, err := exchange(ctx, open, request{Method: "list"})
	if err != nil {
		return nil, err
	}
	if r.Generation != "" {
		return nil, errors.New("managed DC requires explicit registry routing")
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "cloudpiercer", Version: "0.0.1"}, &mcp.ServerOptions{SupportedProtocolVersions: []string{"2026-07-28"}})
	for _, tool := range r.Tools {
		if tool == nil || tool.Name == "" || tool.InputSchema == nil {
			return nil, errors.New("invalid provider tool")
		}
		name := tool.Name
		s.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			r, err := exchange(ctx, open, request{Method: "call", Name: name, Arguments: req.Params.Arguments})
			if err != nil {
				return nil, fmt.Errorf("remote tool: %w", err)
			}
			if r.Result == nil {
				return nil, errors.New("missing provider result")
			}
			return r.Result, nil
		})
	}
	return s, nil
}
