//go:build linux || darwin || windows

package localprovider

import (
	"context"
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

func (a textOptions) check(path string) error {
	if path == "" || len(path) > 4096 {
		return fs.ErrInvalid
	}
	if a.Range != "" || len(a.Options) != 0 || a.Origin != nil && *a.Origin != "llm" {
		return errors.ErrUnsupported
	}
	return nil
}

func (op operations) read(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		textOptions
		Path   string `json:"path"`
		IsURL  bool   `json:"isUrl"`
		Offset int    `json:"offset"`
		Length *int   `json:"length"`
		Sheet  string `json:"sheet"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if err := a.check(a.Path); err != nil {
		return answer("", err)
	}
	if a.IsURL || a.Sheet != "" {
		return answer("", errors.ErrUnsupported)
	}
	return answer(op.grant.ReadFile(ctx, a.Path, a.Offset, a.Length))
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
	// errors. Neither commits a replacement or triggers a fuzzy retry.
	result, err := op.grant.EditBlockExact(ctx, a.Path, a.Old, *a.New, a.Expected)
	return answer(result.Text, err)
}
