//go:build linux || darwin || windows

package localprovider

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Separate grants can point at the same temporary directory. Exclude other
// SDK mutations from the destination check through the move. This is only a
// guarantee among these in-process handlers, not a filesystem no-replace flag.
var moveGuard sync.RWMutex

func (op operations) write(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		Path    string  `json:"path"`
		Content *string `json:"content"`
		Mode    *string `json:"mode"`
		Origin  *string `json:"origin"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if !validPathLength(a.Path) || a.Content == nil {
		return answer("", fs.ErrInvalid)
	}
	if a.Origin != nil && *a.Origin != "llm" {
		return answer("", errors.ErrUnsupported)
	}
	// Preserve absence: materializing the schema's default would authorize
	// replacement of a nonempty file without an explicit rewrite request.
	moveGuard.RLock()
	defer moveGuard.RUnlock()
	text, err := op.grant.WriteFile(ctx, a.Path, *a.Content, a.Mode)
	if a.Mode == nil {
		// The grant's omitted-mode error embeds the path and byte count.
		// Give a static hint without parsing it or claiming a specific cause.
		return answerWithFallback(text, err, "Write failed. Nonempty files require explicit append or rewrite.")
	}
	return answer(text, err)
}

func (op operations) createDirectory(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		Path string `json:"path"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if !validPathLength(a.Path) {
		return answer("", fs.ErrInvalid)
	}
	moveGuard.RLock()
	defer moveGuard.RUnlock()
	return answer(op.grant.CreateDirectory(ctx, a.Path))
}

func (op operations) move(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		Source      string `json:"source"`
		Destination string `json:"destination"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if !slices.Contains(op.grant.Tools, "move_file") {
		return answer("", fs.ErrPermission)
	}
	for _, path := range []string{a.Source, a.Destination} {
		if !validPathLength(path) || strings.ContainsAny(path, "\x00\r\n") {
			return answer("", fs.ErrInvalid)
		}
		if strings.Contains(path, "://") {
			return answer("", errors.ErrUnsupported)
		}
		// Only ordinary relative names resolve from the first granted root.
		// The underlying grant also supports home expansion and cross-root moves.
		if !filepath.IsLocal(path) || path == "~" || strings.HasPrefix(filepath.ToSlash(path), "~/") {
			return answer("", fs.ErrPermission)
		}
	}

	moveGuard.Lock()
	defer moveGuard.Unlock()
	if err := ctx.Err(); err != nil {
		return answer("", err)
	}
	// Only inspect existence under the move grant. No file bytes or stat
	// fields go to the caller. MoveFile still validates both regular entries.
	if a.Source != a.Destination {
		if _, err := op.grant.Files.FileInfo(a.Source); err != nil {
			return answer("", err)
		}
		if _, err := op.grant.Files.FileInfo(a.Destination); err == nil {
			return answer("", fs.ErrExist)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return answer("", err)
		}
	}
	return answer(op.grant.MoveFile(ctx, a.Source, a.Destination))
}
