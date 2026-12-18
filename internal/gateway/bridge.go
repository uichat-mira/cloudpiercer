// Package gateway bridges an explicitly authorized subset of a local MCP provider.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

const (
	timeout = 30 * time.Second
	// DC v0.3.5 caps native terminal waits at 50 seconds. Budget up to
	// 10 seconds for opening a work stream and 5 for result delivery.
	MaxRequestDuration = 65 * time.Second
)

func requestTimeout(q request) time.Duration {
	if q.Method == "call" {
		switch q.Name {
		case "start_process", "read_process_output", "interact_with_process":
			return MaxRequestDuration
		}
	}
	return timeout
}

type request struct {
	Method       string          `json:"method"`
	Name         string          `json:"name,omitempty"`
	Arguments    json.RawMessage `json:"arguments,omitempty"`
	Generation   string          `json:"provider_generation,omitempty"`
	Owner        string          `json:"consumer,omitempty"`
	WantProgress bool            `json:"progress,omitempty"`
}
type response struct {
	Tools         []*mcp.Tool                     `json:"tools,omitempty"`
	Result        *mcp.CallToolResult             `json:"result,omitempty"`
	Error         string                          `json:"error,omitempty"`
	Generation    string                          `json:"provider_generation,omitempty"`
	Progress      *mcp.ProgressNotificationParams `json:"progress,omitempty"`
	ScopedHandles bool                            `json:"scoped_handles,omitempty"`
}

// Provider uses one existing stdio MCP session. Allowed is an immutable,
// explicit local grant. An empty grant exposes no tools.
type Provider struct {
	Session    *mcp.ClientSession
	Generation string
	Allowed    map[string]bool
	Authorize  func(string, json.RawMessage) error
	// RetainedProcessIDs is supplied only by the local native session store.
	// Its IDs are unique for this generation, even after cancellation or eviction.
	RetainedProcessIDs func() map[int]bool
	owned              ownership
	progressMu         sync.Mutex
	progress           map[string]func(*mcp.ProgressNotificationParams)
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
				if p.Generation != "" && (tool.Name == "list_sessions" || tool.Name == "list_searches") {
					copyTool := *tool
					copyTool.Description = "List only this authenticated consumer's current provider sessions; completed process output can remain readable by its original handle."
					tool = &copyTool
				}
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

func (p *Provider) handle(ctx context.Context, q request, progress func(*mcp.ProgressNotificationParams)) response {
	switch q.Method {
	case "list":
		tools, err := p.catalog(ctx)
		if err != nil {
			return response{Error: "provider catalog: " + err.Error()}
		}
		return response{Tools: tools, Generation: p.Generation, ScopedHandles: p.Generation != ""}
	case "call":
		if !p.Allowed[q.Name] {
			return response{Error: "authorization: tool not authorized"}
		}
		if p.Generation != "" {
			if q.Owner == "" {
				return response{Error: "authorization: authenticated consumer required"}
			}
			if (handleTool(q.Name) || q.Generation != "") && q.Generation != p.Generation {
				return response{Error: "handle: missing or stale provider generation; obtain a new handle"}
			}
			leave, err := p.owned.enterProvider(ctx, q.Name, p.RetainedProcessIDs != nil)
			if err != nil {
				return response{Error: "resource wait: " + err.Error()}
			}
			defer leave()
			if err := p.owned.checkProcessState(q.Name); err != nil {
				return response{Error: "handle state: " + err.Error()}
			}
			if handleTool(q.Name) {
				key, err := handleKey(q.Name, q.Arguments)
				if err != nil {
					return response{Error: "handle argument: " + err.Error()}
				}
				if err = p.owned.check(key, q.Owner); err != nil {
					return response{Error: "authorization: " + err.Error()}
				}
			}
			if creation(q.Name) {
				prefix := handlePrefix(q.Name)
				if err := p.owned.reserve(prefix); err != nil {
					switch {
					case q.Name == "start_process" && p.RetainedProcessIDs != nil:
						p.owned.pruneProcesses(p.RetainedProcessIDs)
					case q.Name == "start_search":
						if _, refreshErr := p.searchSnapshot(ctx); refreshErr != nil {
							return response{Error: "resource capacity: search reconciliation unavailable: " + refreshErr.Error()}
						}
					default:
						return response{Error: "resource capacity: " + err.Error()}
					}
					if err := p.owned.reserve(prefix); err != nil {
						return response{Error: "resource capacity: " + err.Error()}
					}
				}
				defer p.owned.release(prefix)
			}
			if q.Name == "list_sessions" || q.Name == "list_searches" {
				return p.listOwned(ctx, q)
			}
		} else if q.Generation != "" {
			return response{Error: "handle: provider generation unavailable"}
		}
		if p.Authorize != nil {
			if err := p.Authorize(q.Name, q.Arguments); err != nil {
				return response{Error: "local grant check: " + err.Error()}
			}
		}
		params := &mcp.CallToolParams{Name: q.Name, Arguments: q.Arguments}
		if q.WantProgress && progress != nil {
			token, release := p.registerProgress(progress)
			defer release()
			params.SetProgressToken(token)
		}
		r, err := p.Session.CallTool(ctx, params)
		if err != nil || r == nil {
			if p.Generation != "" && q.Name == "start_process" {
				if p.RetainedProcessIDs == nil {
					p.owned.markProcessUncertain()
				}
				if err == nil {
					err = errors.New("missing provider result")
				}
				return response{Error: "provider RPC: process creation outcome unknown; do not replay: " + err.Error()}
			}
			if err != nil {
				return response{Error: "provider RPC: " + err.Error()}
			}
			return response{Error: "provider RPC: missing provider result"}
		}
		if p.Generation != "" && q.Name == "get_more_search_results" && r.IsError {
			key, keyErr := handleKey(q.Name, q.Arguments)
			if keyErr == nil && nativeText(r) == "Error reading search results: Search session "+key[len("search:"):]+" not found" {
				p.owned.forgetSearch(key)
			}
		}
		if p.Generation != "" && !r.IsError && creation(q.Name) {
			key, err := createdKey(q.Name, r)
			if err != nil {
				if q.Name == "start_process" {
					if p.RetainedProcessIDs == nil {
						p.owned.markProcessUncertain()
					}
					return response{Error: "handle creation: process creation outcome unknown; do not replay: " + err.Error()}
				}
				return response{Error: "handle creation: " + err.Error()}
			}
			if err = p.owned.bind(key, q.Owner); err != nil {
				return response{Error: "handle creation: " + err.Error()}
			}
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
		return response{Error: "request: unsupported operation"}
	}
}

// ServeWork handles one bounded request. The work stream is owned by Device.
func (p *Provider) ServeWork(ctx context.Context, c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	raw, err := transport.ReadFrame(c, transport.MaxRequestFrameSize)
	if err != nil {
		return
	}
	var q request
	if err := json.Unmarshal(raw, &q); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout(q))
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := c.SetDeadline(deadline); err != nil || ctx.Err() != nil {
		return
	}
	// Closing the peer work stream is cancellation of this request only.
	// The request frame is complete; no further peer data is valid.
	readerDone := make(chan struct{})
	go func() { defer close(readerDone); var b [1]byte; _, _ = c.Read(b[:]); cancel() }()
	defer func() { _ = c.SetReadDeadline(time.Now()); <-readerDone }()
	// Isolate progress backpressure from the shared SDK notification handler.
	// Intermediate progress is best-effort; final results are never discarded.
	updates := make(chan *mcp.ProgressNotificationParams, 16)
	finished := make(chan struct{})
	writerDone := make(chan struct{})
	write := func(r response) error {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if len(b) > transport.MaxFrameSize {
			b = []byte(`{"error":"resource capacity: provider response exceeds 16 MiB result limit; request smaller pages or batches"}`)
		}
		return transport.WriteFrame(c, b, transport.MaxFrameSize)
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	go func() {
		defer close(writerDone)
		send := func(n *mcp.ProgressNotificationParams) bool {
			if ctx.Err() != nil {
				return false
			}
			if err := write(response{Progress: n}); err != nil {
				cancel()
				return false
			}
			return true
		}
		for {
			select {
			case <-ctx.Done():
				return
			case n := <-updates:
				if !send(n) {
					return
				}
			case <-finished:
				for {
					select {
					case n := <-updates:
						if !send(n) {
							return
						}
					default:
						return
					}
				}
			}
		}
	}()
	r := p.handle(ctx, q, func(n *mcp.ProgressNotificationParams) {
		select {
		case <-ctx.Done():
		case updates <- n:
		default:
		}
	})
	close(finished)
	<-writerDone
	if ctx.Err() == nil {
		_ = write(r)
	}

}

type OpenFunc func(context.Context) (net.Conn, error)

func exchange(ctx context.Context, open OpenFunc, q request) (response, error) {
	return exchangeProgress(ctx, open, q, nil)
}
func exchangeProgress(ctx context.Context, open OpenFunc, q request, progress func(*mcp.ProgressNotificationParams)) (response, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout(q))
	defer cancel()
	var r response
	c, err := open(ctx)
	if err != nil {
		return r, fmt.Errorf("transport open: %w", err)
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err := c.SetDeadline(deadline); err != nil {
		return r, fmt.Errorf("transport deadline: %w", err)
	}
	b, err := json.Marshal(q)
	if err != nil {
		return r, fmt.Errorf("request encoding: %w", err)
	}
	if err := transport.WriteFrame(c, b, transport.MaxRequestFrameSize); err != nil {
		return r, fmt.Errorf("transport write request: %w", err)
	}
	for {
		b, err = transport.ReadFrame(c, transport.MaxFrameSize)
		if err != nil {
			if ctx.Err() != nil {
				return r, fmt.Errorf("request interrupted: %w", ctx.Err())
			}
			return r, fmt.Errorf("transport read response: %w", err)
		}
		r = response{}
		if err = json.Unmarshal(b, &r); err != nil {
			return r, fmt.Errorf("device response decoding: %w", err)
		}
		if r.Progress != nil {
			if progress != nil {
				progress(r.Progress)
			}
			continue
		}
		if r.Error != "" {
			return r, errors.New("device: " + r.Error)
		}
		return r, nil
	}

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
	s := mcp.NewServer(&mcp.Implementation{Name: "cloudpiercer", Version: "0.0.1"}, nil)
	for _, tool := range r.Tools {
		if tool == nil || tool.Name == "" || tool.InputSchema == nil {
			return nil, errors.New("invalid provider tool")
		}
		name := tool.Name
		s.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			r, err := exchange(ctx, open, request{Method: "call", Name: name, Arguments: req.Params.Arguments})
			if err != nil {
				return nil, err
			}
			if r.Result == nil {
				return nil, errors.New("device response: missing provider result")
			}
			return r.Result, nil
		})
	}
	return s, nil
}
