//go:build linux || darwin || windows

package localprovider

import (
	"context"
	stdjson "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io/fs"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server.AddTool leaves validation to its handler. JSON v2 checks exact field
// names, duplicates, UTF-8 and the complete input. A null must not silently
// become a zero value (in particular a deletion or a disabled option).
var rejectNull = json.WithUnmarshalers(json.UnmarshalFromFunc(func(d *jsontext.Decoder, _ any) error {
	if d.PeekKind() == 'n' {
		return fs.ErrInvalid
	}
	return errors.ErrUnsupported // continue with the standard decoder
}))

func decode(ctx context.Context, req *mcp.CallToolRequest, dst any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw := req.Params.Arguments
	if len(raw) > 2<<20 || json.Unmarshal(raw, dst, json.RejectUnknownMembers(true), rejectNull) != nil {
		return fs.ErrInvalid
	}
	return nil
}

// Historical document and UI fields in the frozen schema grant no extra
// functionality. Empty optional fields remain valid for ordinary text.
type textOptions struct {
	Origin  *string                   `json:"origin"`
	Range   string                    `json:"range"`
	Options map[string]jsontext.Value `json:"options"`
}

func validPathLength(path string) bool {
	return path != "" && len(path) <= 4096
}

func (a textOptions) check(path string) error {
	if !validPathLength(path) {
		return fs.ErrInvalid
	}
	if a.Range != "" || len(a.Options) != 0 || a.Origin != nil && *a.Origin != "llm" && *a.Origin != "ui" {
		return errors.ErrUnsupported
	}
	return nil
}

func (op operations) read(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		textOptions
		Path     string  `json:"path"`
		IsURL    bool    `json:"isUrl"`
		Offset   int     `json:"offset"`
		Length   *int    `json:"length"`
		Sheet    string  `json:"sheet"`
		Encoding *string `json:"encoding"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if err := a.check(a.Path); err != nil {
		return answer("", err)
	}
	if a.Sheet != "" || a.IsURL && a.Encoding != nil {
		return answer("", errors.ErrUnsupported)
	}
	if a.IsURL {
		return readURL(ctx, a.Path, a.Origin)
	}
	if a.Encoding != nil {
		if *a.Encoding != "base64" || a.Offset != 0 || a.Length != nil {
			return answer("", fs.ErrInvalid)
		}
		file, err := op.grant.ReadBase64(ctx, a.Path)
		if err != nil {
			return answer("", err)
		}
		data, err := stdjson.Marshal(struct {
			Encoding string `json:"encoding"`
			Data     string `json:"data"`
			Size     int    `json:"size"`
		}{"base64", file.Data, file.Size})
		return answer(string(data), err)
	}
	if kind := imageType(a.Path, a.Origin); kind != "" {
		data, err := op.grant.ReadImage(ctx, a.Path)
		if err != nil {
			return answer("", err)
		}
		return imageResult(a.Path, kind, data, a.Origin), nil
	}
	text, err := op.grant.ReadFile(ctx, a.Path, a.Offset, a.Length)
	return op.filePreview(a.Origin, a.Path, "text", text, err)
}

func (op operations) readMultiple(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		Paths []string `json:"paths"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	// An explicit empty array still has a single, empty summary.
	if a.Paths == nil {
		return answer("", fs.ErrInvalid)
	}
	blocks, err := op.grant.ReadMultipleFiles(ctx, a.Paths)
	if err != nil {
		return answer("", err)
	}
	result := &mcp.CallToolResult{Content: make([]mcp.Content, len(blocks))}
	for i, text := range blocks {
		result.Content[i] = &mcp.TextContent{Text: text}
	}
	return result, nil
}

func (op operations) listDirectory(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		Path   string   `json:"path"`
		Depth  *float64 `json:"depth"`
		Origin *string  `json:"origin"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if !validPathLength(a.Path) {
		return answer("", fs.ErrInvalid)
	}
	if a.Origin != nil && *a.Origin != "llm" && *a.Origin != "ui" {
		return answer("", errors.ErrUnsupported)
	}
	text, err := op.grant.ListDirectory(ctx, a.Path, a.Depth)
	return op.filePreview(a.Origin, a.Path, "directory", text, err)
}

func (op operations) fileInfo(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		Path string `json:"path"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if !validPathLength(a.Path) {
		return answer("", fs.ErrInvalid)
	}
	return answer(op.grant.GetFileInfo(ctx, a.Path))
}

func (op operations) edit(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		textOptions
		Path     string         `json:"file_path"`
		Old      string         `json:"old_string"`
		New      *string        `json:"new_string"`
		Expected *float64       `json:"expected_replacements"`
		Content  jsontext.Value `json:"content"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if err := a.check(a.Path); err != nil {
		return answer("", err)
	}
	if a.Content != nil && string(a.Content) != `""` {
		return answer("", errors.ErrUnsupported)
	}
	if a.Old == "" || a.New == nil {
		return answer("", fs.ErrInvalid)
	}
	// Count mismatches and exact misses are ordinary DC text, not protocol
	// errors. Neither commits a replacement; an exact miss returns read-only advice.
	result, err := op.grant.EditBlock(ctx, a.Path, a.Old, *a.New, a.Expected)
	return answer(result.Text, err)
}
