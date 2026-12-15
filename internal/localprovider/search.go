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
	if a.Pattern == "" || a.Path == "" || a.ContextLines != nil && *a.ContextLines < 0 || a.MaxResults != nil && *a.MaxResults < 0 || a.Timeout != nil && *a.Timeout < 0 {
		return answer("", fs.ErrInvalid)
	}
	if a.Origin != "llm" && a.Origin != "ui" {
		return answer("", errors.ErrUnsupported)
	}

	// The grant owns the published session after the first response.
	var run dcgrant.SearchRun
	var kind string
	opt := dcgrant.SearchOptions{Detached: true, TimeoutMS: a.Timeout, EarlyTermination: a.EarlyTermination}
	maxResults := 0
	if a.MaxResults != nil {
		maxResults = *a.MaxResults
	}
	var err error
	switch a.Type {
	case "files":
		kind = "file"
		run, err = op.grant.BeginFileSearch(ctx, a.Path, localfs.FileQuery{Pattern: a.Pattern, FilePattern: a.FilePattern, IncludeHidden: a.IncludeHidden, CaseSensitive: !a.IgnoreCase, Literal: a.Literal, MaxResults: maxResults}, opt)
	case "content":
		kind = "content"
		run, err = op.grant.BeginTextSearch(ctx, a.Path, localfs.TextQuery{
			Pattern: a.Pattern, FilePattern: a.FilePattern,
			IncludeHidden: a.IncludeHidden, ContextLines: a.ContextLines,
			CaseSensitive: !a.IgnoreCase, Literal: a.Literal, MaxResults: maxResults,
		}, opt)
	default:
		return answer("", fs.ErrInvalid)
	}
	if err != nil {
		return answer("", err)
	}

	id := run.ID
	_ = run.AwaitInitial(ctx)
	page, err := op.preview(ctx, id)
	if err != nil {
		return answer("", err)
	}
	if page != nil && page.Outcome == "failed" {
		return answerWithFallback("", errors.New("search failed"), "Search failed: local operation failed.")
	}
	// The gateway binds only the first line of the first text item. Do not
	// include the root, internal structured facts or invented runtime data.
	var out strings.Builder
	status := "RUNNING"
	if page != nil && page.IsComplete {
		status = "COMPLETED"
	}
	fmt.Fprintf(&out, "Started %s search session: %s\nStatus: %s\n", kind, id, status)
	if page != nil {
		writeTotal(&out, *page)
		if page.ReturnedCount > 0 {
			out.WriteString("\nInitial results:\n")
			writeRows(&out, page.Rows)
			if page.TotalResults > page.ReturnedCount {
				fmt.Fprintf(&out, "... and %d more results\n", page.TotalResults-page.ReturnedCount)
			}
		}
	}
	if page != nil {
		writeSearchEnd(&out, *page)
	} else {
		out.WriteString("\n🔄 Search in progress. Use get_more_search_results to get more results.")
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
			_ = op.grant.DiscardUnpublishedSearch(context.WithoutCancel(ctx), id)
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
	if errors.Is(err, dcgrant.ErrSearchPageLimit) {
		return answerWithFallback("", err, "Search page exceeds response budget. Request a smaller length or tail.")
	}
	if err != nil {
		return answer("", err)
	}
	if page.Outcome == "failed" {
		return answer("", errors.New("search failed"))
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Search session: %s\n", a.ID)
	if page.IsComplete {
		out.WriteString("Status: COMPLETED\n")
	} else {
		out.WriteString("Status: IN PROGRESS\n")
	}
	writeTotal(&out, page)
	n := page.ReturnedCount
	switch {
	case !page.IsComplete && n == 0:
		fmt.Fprintf(&out, "\nStill running: %d results so far", page.TotalResults)
		if a.Offset >= 0 {
			fmt.Fprintf(&out, ", none at offset %d yet", a.Offset)
		}
		out.WriteString(".")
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
		if a.Offset >= 0 && a.Offset+n < page.TotalResults {
			fmt.Fprintf(&out, "\n📖 More results available. Use get_more_search_results with offset: %d", a.Offset+n)
		} else if !page.IsComplete {
			out.WriteString("\nStill running: more may come.")
		}
	}
	if page.IsComplete {
		writeSearchEnd(&out, page)
	}
	return answer(out.String(), nil)
}

func writeSearchEnd(out *strings.Builder, page dcgrant.SearchPage) {
	if page.SkippedLines > 0 {
		lines := fmt.Sprintf("%d lines", page.SkippedLines)
		if page.SkippedLines == 1 {
			lines = "a line"
		}
		files := strings.Join(page.SkippedFiles, ", ")
		if more := page.SkippedFileCount - len(page.SkippedFiles); more > 0 {
			files += fmt.Sprintf(" and %d more files", more)
		}
		exclude := "those files (filePattern) if they aren't"
		if page.SkippedFileCount == 1 {
			exclude = "that file (filePattern) if it isn't"
		}
		fmt.Fprintf(out, "\nSkipped %s over 256 MB in %s: too long to search. Searching again gives the same result; exclude %s needed.", lines, files, exclude)
	}
	switch page.Outcome {
	case "":
		out.WriteString("\n🔄 Search in progress. Use get_more_search_results to get more results.")
	case "timed_out":
		fmt.Fprintf(out, "\n⏱️ Stopped after %d ms: results may be incomplete.", page.TimeoutMS)
	case "stopped":
		out.WriteString("\n⏹️ Stopped on request: results may be incomplete.")
	case "max_results":
		fmt.Fprintf(out, "\nStopped at maxResults (%d): there may be more.", page.MaxResults)
	case "partial":
		out.WriteString("\n⚠️ Completed, but some files couldn't be searched: local operation failed.")
	case "failed":
		out.WriteString("\nSearch failed: local operation failed.")
	default:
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
