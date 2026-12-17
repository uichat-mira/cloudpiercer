//go:build linux || darwin || windows

package localprovider

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (op operations) write(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		Path     string  `json:"path"`
		Content  *string `json:"content"`
		Mode     *string `json:"mode"`
		Origin   *string `json:"origin"`
		Encoding *string `json:"encoding"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if !validPathLength(a.Path) || a.Content == nil {
		return answer("", fs.ErrInvalid)
	}
	if a.Origin != nil && *a.Origin != "llm" && *a.Origin != "ui" {
		return answer("", errors.ErrUnsupported)
	}
	// Preserve absence: materializing the schema's default would authorize
	// replacement of a nonempty file without an explicit rewrite request.
	if a.Encoding != nil {
		if *a.Encoding != "base64" || a.Mode != nil && *a.Mode != "rewrite" {
			return answer("", fs.ErrInvalid)
		}
		size, err := op.grant.ReplaceBase64(ctx, a.Path, *a.Content)
		return answer(fmt.Sprintf("Successfully wrote %d bytes to %s", size, a.Path), err)
	}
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
	if !validPathLength(a.Source) || !validPathLength(a.Destination) {
		return answer("", fs.ErrInvalid)
	}
	return answer(op.grant.MoveFile(ctx, a.Source, a.Destination))
}
