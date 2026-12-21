package localprovider

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func ui(origin *string) bool { return origin != nil && *origin == "ui" }
func previewMetadata(path, kind string) map[string]any {
	return map[string]any{"fileName": filepath.Base(path), "filePath": path, "fileType": kind}
}
func (op operations) filePreview(origin *string, path, kind, text string, err error) (*mcp.CallToolResult, error) {
	r, e := answer(text, err)
	if err == nil && ui(origin) {
		r.StructuredContent = previewMetadata(op.grant.Files.DisplayPath(path), kind)
	}
	return r, e
}

func imageType(path string, origin *string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png", ".webp", ".gif", ".bmp":
		return "image/" + strings.ToLower(filepath.Ext(path)[1:])
	case ".svg":
		if ui(origin) {
			return "image/svg+xml"
		}
	}
	return ""
}

func imageResult(path, kind string, data []byte, origin *string) *mcp.CallToolResult {
	if ui(origin) {
		meta := previewMetadata(path, "image")
		meta["mimeType"] = kind
		return &mcp.CallToolResult{StructuredContent: meta, Content: []mcp.Content{&mcp.TextContent{Text: base64.StdEncoding.EncodeToString(data)}}}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.TextContent{Text: fmt.Sprintf("Image file: %s (%s)\n", path, kind)},
		&mcp.ImageContent{Data: data, MIMEType: kind}}}
}

func readURL(ctx context.Context, path string, origin *string) (*mcp.CallToolResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil || req.URL.Host == "" {
		return answerWithFallback("", fmt.Errorf("invalid URL"), "Invalid URL.")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return answerWithFallback("", err, "Failed to fetch URL: "+err.Error())
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return answerWithFallback("", fmt.Errorf("HTTP failure"), fmt.Sprintf("Failed to fetch URL: HTTP error! Status: %d", resp.StatusCode))
	}
	kind, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	// MCP returns a single result. Stop consuming a stream once it cannot fit
	// the existing transport frame, even for chunked or decompressed bodies.
	body := resp.Body
	if strings.HasPrefix(kind, "image/") && (kind != "image/svg+xml" || ui(origin)) {
		var data bytes.Buffer
		if err := copyResponse(&data, body); err != nil {
			return answerWithFallback("", err, "Failed to read URL: "+err.Error())
		}
		return imageResult(path, kind, data.Bytes(), origin), nil
	}
	var text strings.Builder
	if err := copyResponse(&text, body); err != nil {
		return answerWithFallback("", err, "Failed to read URL: "+err.Error())
	}
	r, _ := answer(strings.TrimPrefix(text.String(), "\ufeff"), nil)
	if ui(origin) {
		r.StructuredContent = previewMetadata(path, "text")
	}
	return r, nil
}

func copyResponse(dst io.Writer, body io.Reader) error {
	n, err := io.Copy(dst, io.LimitReader(body, transport.MaxFrameSize+1))
	if n > transport.MaxFrameSize {
		return transport.ErrFrameTooLarge
	}
	return err
}
