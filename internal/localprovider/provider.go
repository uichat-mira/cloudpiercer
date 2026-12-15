//go:build linux || darwin || windows

// Package localprovider connects a single host-owned dcgrant to one in-memory
// MCP client and the explicit candidate Device entry point.
package localprovider

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

// Selected entries from docs/evidence/rel014/catalog.json, Desktop Commander v0.3.5,
// d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b. MIT © 2024-2025 Eduard Ruzga
// and Desktop Commander Contributors. See docs/evidence/rel016/LICENSE.
//
//go:embed catalog.json
var catalog []byte

// Connect borrows a dedicated, immutable grant from dcgrant.Prepare. A shared
// Device must enforce consumer ownership at its gateway. The host must drain both SDK endpoints using
// the returned close function before closing the grant and its snapshots.
func Connect(ctx context.Context, g *dcgrant.Grant) (*mcp.ClientSession, func() error, error) {
	s, err := newServer(g)
	if err != nil {
		return nil, nil, err
	}
	return connect(ctx, s)
}

func connect(ctx context.Context, s *mcp.Server) (*mcp.ClientSession, func() error, error) {
	return connectWithOptions(ctx, s, nil)
}
func connectWithOptions(ctx context.Context, s *mcp.Server, opts *mcp.ClientOptions) (*mcp.ClientSession, func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	a, b := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, a, nil)
	if err != nil {
		return nil, nil, err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "local-host", Version: "0.0.1"}, opts)
	cs, err := client.Connect(ctx, b, nil)
	if err != nil {
		return nil, nil, errors.Join(err, ss.Close())
	}
	return cs, func() error { return errors.Join(cs.Close(), ss.Close()) }, nil
}

type operations struct{ grant *dcgrant.Grant }

func newServer(g *dcgrant.Grant) (*mcp.Server, error) {
	return newServerWithTerminal(g, nil)
}

func newServerWithTerminal(g *dcgrant.Grant, terminal *terminalOperations) (*mcp.Server, error) {
	if g == nil || g.Files == nil || len(g.Tools) == 0 {
		return nil, fs.ErrPermission
	}
	var tools []mcp.Tool
	if err := json.Unmarshal(catalog, &tools); err != nil {
		return nil, err
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "cloudpiercer-local", Version: "0.0.1"}, nil)
	op := operations{g}
	registered := 0
	for i := range tools {
		t := &tools[i]
		if !slices.Contains(g.Tools, t.Name) {
			continue
		}
		switch t.Name {
		case "read_file":
			t.Description = "Read local text pages, or explicitly choose encoding=base64 to read one complete file (max 1 MiB raw). No URL or document options."
			if err := addByteEncoding(t); err != nil {
				return nil, err
			}
			s.AddTool(t, op.read)
		case "read_multiple_files":
			t.Description = "Read up to 64 local text files. Returns a summary followed by successful pages in request order."
			s.AddTool(t, op.readMultiple)
		case "write_file":
			t.Description = "Write local UTF-8 text; existing nonempty text requires append or rewrite. Choose encoding=base64 for complete byte replacement (max 1 MiB raw, no append)."
			if err := addByteEncoding(t); err != nil {
				return nil, err
			}
			s.AddTool(t, op.write)
		case "create_directory":
			t.Description = "Create a local directory and missing parents within the granted directories."
			s.AddTool(t, op.createDirectory)
		case "move_file":
			t.Description = "Move a local file, directory or link entry within or between granted directories. Uses native rename or cross-volume copy and removal."
			s.AddTool(t, op.move)
		case "list_directory":
			t.Description = "List local entries in a granted directory as text. Default depth 2, maximum 64. No UI."
			s.AddTool(t, op.listDirectory)
		case "get_file_info":
			t.Description = "Get basic local file or directory metadata without reading contents."
			s.AddTool(t, op.fileInfo)
		case "edit_block":
			t.Description = "Exact replacement in an existing local text file; an exact miss returns read-only fuzzy advice. Supply old_string and new_string."
			s.AddTool(t, op.edit)
		case "start_search":
			t.Description = "Search a granted directory for filenames or a granted directory/file for content using regex or literal matching. Returns a live search session."
			s.AddTool(t, op.start)
		case "get_more_search_results":
			t.Description = "Read a page from a live or completed local search. Paths are relative to the search root."
			s.AddTool(t, op.page)
		case "list_searches":
			t.Description = "List search IDs for this grant."
			s.AddTool(t, op.list)
		case "stop_search":
			t.Description = "Stop a local search, retaining its results until expiry."
			s.AddTool(t, op.stop)
		default:
			if !g.HostExecution || terminal == nil || !terminal.register(s, t) {
				return nil, errors.ErrUnsupported
			}
		}
		registered++
	}
	// Like gateway.CheckCatalog, never present a partial grant as ready.
	if registered != len(g.Tools) {
		return nil, errors.ErrUnsupported
	}
	return s, nil
}

// Extend only the two advertised byte-capable schemas; the upstream
// frozen catalog remains an unmodified evidence asset.
func addByteEncoding(t *mcp.Tool) error {
	b, err := json.Marshal(t.InputSchema)
	if err != nil {
		return err
	}
	var schema map[string]any
	if err := json.Unmarshal(b, &schema); err != nil {
		return err
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return fs.ErrInvalid
	}
	props["encoding"] = map[string]any{"type": "string", "enum": []string{"base64"}, "description": "Explicit complete-file Base64 byte mode; omit for original text behavior."}
	t.InputSchema = schema
	return nil
}

// Keep tool errors distinct from SDK call failures. Never forward filesystem
// errors, decoder diagnostics or request data in an error response.
func answer(text string, err error) (*mcp.CallToolResult, error) {
	return answerWithFallback(text, err, "Local operation failed.")
}

func answerWithFallback(text string, err error, fallback string) (*mcp.CallToolResult, error) {
	switch {
	case err == nil:
	case errors.Is(err, localfs.ErrMoveSourceRetained):
		text = "Destination published; source retained or partially removed. Inspect both locations before retrying."
	case errors.Is(err, context.Canceled):
		return nil, context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		text = "Local operation timed out."
	case errors.Is(err, fs.ErrPermission):
		text = "Access denied."
	case errors.Is(err, fs.ErrNotExist):
		text = "File or search not found."
	case errors.Is(err, fs.ErrExist):
		text = "Destination already exists."
	case errors.Is(err, fs.ErrInvalid):
		text = "Invalid arguments."
	case errors.Is(err, errors.ErrUnsupported):
		text = "Unsupported local operation or option."
	case errors.Is(err, localfs.ErrFileLimit), errors.Is(err, localfs.ErrSearchLimit):
		text = "Local limit exceeded."
	default:
		text = fallback
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: err != nil}, nil
}
