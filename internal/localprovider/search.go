//go:build linux || darwin || windows

// Public text adapted from Desktop Commander v0.3.5 src/handlers/search-answers.ts
// and search-handlers.ts, d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package localprovider

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

type searchArgs struct {
	Path             string `json:"path"`
	Pattern          string `json:"pattern"`
	Type             string `json:"searchType"`
	FilePattern      string `json:"filePattern"`
	IgnoreCase       bool   `json:"ignoreCase"`
	IncludeHidden    bool   `json:"includeHidden"`
	ContextLines     *int   `json:"contextLines"`
	MaxResults       *int   `json:"maxResults"`
	Timeout          *int   `json:"timeout_ms"`
	EarlyTermination *bool  `json:"earlyTermination"`
	Literal          bool   `json:"literalSearch"`
	Origin           string `json:"origin"`
}

func (op operations) start(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	a := searchArgs{Type: "files", IgnoreCase: true, Origin: "llm"}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if a.Pattern == "" || a.Path == "" || a.ContextLines != nil && *a.ContextLines < 0 || a.MaxResults != nil && *a.MaxResults < 0 {
		return answer("", fs.ErrInvalid)
	}
	if a.Origin != "llm" || a.Timeout != nil || a.EarlyTermination != nil && *a.EarlyTermination {
		return answer("", errors.ErrUnsupported)
	}

	// Finish within the request lifetime. Only dcgrant keeps the snapshot.
	var id, kind string
	maxResults := 0
	if a.MaxResults != nil {
		maxResults = *a.MaxResults
	}
	var err error
	switch a.Type {
	case "files":
		kind = "file"
		id, err = op.grant.StartFileSearch(ctx, a.Path, localfs.FileQuery{Pattern: a.Pattern, FilePattern: a.FilePattern, IncludeHidden: a.IncludeHidden, CaseSensitive: !a.IgnoreCase, Literal: a.Literal, MaxResults: maxResults})
	case "content":
		kind = "content"
		id, err = op.grant.StartTextSearch(ctx, a.Path, localfs.TextQuery{
			Pattern: a.Pattern, FilePattern: a.FilePattern,
			IncludeHidden: a.IncludeHidden, ContextLines: a.ContextLines,
			CaseSensitive: !a.IgnoreCase, Literal: a.Literal, MaxResults: maxResults,
		})
	default:
		return answer("", fs.ErrInvalid)
	}
	if err != nil {
		return answer("", err)
	}

	page, err := op.preview(ctx, id)
	if err != nil {
		return answer("", err)
	}
	// The gateway binds only the first line of the first text item. Do not
	// include the root, internal structured facts or invented runtime data.
	var out strings.Builder
	fmt.Fprintf(&out, "Started %s search session: %s\nStatus: COMPLETED\n", kind, id)
	if page != nil {
		writeTotal(&out, *page)
		if page.ReturnedCount > 0 {
			out.WriteString("\nInitial results:\n")
			writeRows(&out, page.Rows)
			if page.HasMoreResults {
				fmt.Fprintf(&out, "... and %d more results\n", page.TotalResults-page.ReturnedCount)
			}
		}
	}
	if page != nil {
		writeSearchEnd(&out, *page)
	} else {
		out.WriteString("\n✅ Search completed.")
	}
	return answer(out.String(), nil)
}

// A cancellation may arrive after the scan commits but before its ID can
// be returned. Only discard this completed snapshot if stop was granted.
// Otherwise the existing expiry and Grant.Close still bound its lifetime.
func (op operations) preview(ctx context.Context, id string) (*dcgrant.SearchPage, error) {
	var page *dcgrant.SearchPage
	var err error
	if slices.Contains(op.grant.Tools, "get_more_search_results") {
		p, e := op.grant.GetMoreSearchResults(ctx, id, 0, new(10))
		page, err = &p, e
	}
	if canceled := ctx.Err(); canceled != nil {
		if slices.Contains(op.grant.Tools, "stop_search") {
			_ = op.grant.StopSearch(context.WithoutCancel(ctx), id)
		}
		return nil, canceled
	}
	return page, err
}

func (op operations) page(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		ID     string `json:"sessionId"`
		Offset int    `json:"offset"`
		Length *int   `json:"length"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if a.ID == "" || a.Length != nil && *a.Length < 1 {
		return answer("", fs.ErrInvalid)
	}
	page, err := op.grant.GetMoreSearchResults(ctx, a.ID, a.Offset, a.Length)
	if err != nil {
		return answer("", err)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Search session: %s\n", a.ID)
	if !page.IsComplete {
		// A concurrent list_searches can reveal the ID while start is waiting.
		out.WriteString("Status: IN PROGRESS\nStill running: no snapshot yet.")
		return answer(out.String(), nil)
	}
	out.WriteString("Status: COMPLETED\n")
	writeTotal(&out, page)
	n := page.ReturnedCount
	switch {
	case page.TotalResults == 0:
		out.WriteString("\nNo matches found.")
	case n == 0:
		fmt.Fprintf(&out, "\nNo results at offset %d (%d in total).", a.Offset, page.TotalResults)
	default:
		if a.Offset < 0 {
			fmt.Fprintf(&out, "Showing last %d results\n", n)
		} else {
			fmt.Fprintf(&out, "Showing results %d-%d\n", a.Offset, a.Offset+n-1)
		}
		out.WriteString("\nResults:\n")
		writeRows(&out, page.Rows)
		if page.HasMoreResults {
			fmt.Fprintf(&out, "\n📖 More results available. Use get_more_search_results with offset: %d", a.Offset+n)
		}
	}
	writeSearchEnd(&out, page)
	return answer(out.String(), nil)
}

func writeSearchEnd(out *strings.Builder, page dcgrant.SearchPage) {
	if page.MaxResults > 0 && page.TotalMatches >= page.MaxResults {
		fmt.Fprintf(out, "\nStopped at maxResults (%d): there may be more.", page.MaxResults)
	} else {
		out.WriteString("\n✅ Search completed.")
	}
}

func writeTotal(out *strings.Builder, page dcgrant.SearchPage) {
	fmt.Fprintf(out, "Total results: %d match", page.TotalMatches)
	if page.TotalMatches != 1 {
		out.WriteString("es")
	}
	if page.TotalResults > page.TotalMatches {
		fmt.Fprintf(out, " (%d rows with context)", page.TotalResults)
	}
	out.WriteByte('\n')
}

func writeRows(out *strings.Builder, rows []dcgrant.SearchRow) {
	for _, r := range rows {
		text := r.Match
		units := 0
		for i, ch := range text {
			units += utf16.RuneLen(ch)
			if units > 100 {
				text = text[:i] + "..."
				break
			}
		}
		switch {
		case r.Type == "file":
			fmt.Fprintf(out, "📁 %s\n", r.File)
		case r.Context:
			fmt.Fprintf(out, "   %s:%d · %s\n", r.File, r.Line, text)
		default:
			fmt.Fprintf(out, "📄 %s:%d - %s\n", r.File, r.Line, text)
		}
	}
}

func (op operations) list(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := decode(ctx, req, &struct{}{}); err != nil {
		return answer("", err)
	}
	ids, err := op.grant.ListSearches(ctx)
	if err != nil {
		return answer("", err)
	}
	if len(ids) == 0 {
		return answer("No active searches.", nil)
	}
	return answer(fmt.Sprintf("Active Searches (%d):\n\nSession: %s", len(ids), strings.Join(ids, "\nSession: ")), nil)
}

func (op operations) stop(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		ID string `json:"sessionId"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if a.ID == "" {
		return answer("", fs.ErrInvalid)
	}
	if err := op.grant.StopSearch(ctx, a.ID); err != nil {
		return answer("", err)
	}
	return answer("Search session "+a.ID+" terminated successfully.", nil)
}
