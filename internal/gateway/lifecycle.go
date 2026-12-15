package gateway

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	processListLine  = regexp.MustCompile("^(?:PID: (-?[0-9]+), Blocked: (?:true|false), Runtime: [0-9]+s|PID: (-?[0-9]+) \\(node:local\\), Timeout: [0-9]+ms)$")
	searchListHeader = regexp.MustCompile("^Active Searches \\([0-9]+\\):$")
	searchListLine   = regexp.MustCompile("(?m)^Session: (" + searchIDPattern + ")$")
)

func nativeText(r *mcp.CallToolResult) string {
	if r == nil || len(r.Content) != 1 {
		return ""
	}
	if t, ok := r.Content[0].(*mcp.TextContent); ok {
		return t.Text
	}
	return ""
}

func processSnapshot(text string) (map[string]string, error) {
	out := make(map[string]string)
	if text == "No active sessions" {
		return out, nil
	}
	for _, line := range strings.Split(text, "\n") {
		m := processListLine.FindStringSubmatch(line)
		if len(m) != 3 {
			return nil, errors.New("unrecognized DC process listing")
		}
		id := m[1] + m[2]
		if _, exists := out[id]; exists {
			return nil, errors.New("ambiguous DC process listing")
		}
		out[id] = line
	}
	return out, nil
}

func searchPresence(text string) (map[string]bool, error) {
	out := make(map[string]bool)
	if text == "No active searches." {
		return out, nil
	}
	header, _, _ := strings.Cut(text, "\n")
	if !searchListHeader.MatchString(header) {
		return nil, errors.New("unrecognized DC search listing")
	}
	// DC interpolates arbitrary search patterns into its textual listing.
	// A forged line can only conservatively retain an already-owned entry;
	// never interpret a pattern as evidence of status or new ownership.
	for _, match := range searchListLine.FindAllStringSubmatch(text, -1) {
		out[match[1]] = true
	}
	if len(out) == 0 {
		return nil, errors.New("missing DC search identifiers")
	}
	return out, nil
}

func (p *Provider) searchSnapshot(ctx context.Context) (map[string]bool, error) {
	r, err := p.Session.CallTool(ctx, &mcp.CallToolParams{Name: "list_searches", Arguments: map[string]any{}})
	if err != nil {
		return nil, err
	}
	if r == nil || r.IsError {
		return nil, errors.New("DC search listing failed")
	}
	present, err := searchPresence(nativeText(r))
	if err != nil {
		return nil, err
	}
	p.owned.reconcileSearches(present)
	return present, nil
}

func (p *Provider) listOwned(ctx context.Context, q request) response {
	var lines []string
	switch q.Name {
	case "list_sessions":
		r, err := p.Session.CallTool(ctx, &mcp.CallToolParams{Name: q.Name, Arguments: map[string]any{}})
		if err != nil {
			return response{Error: "provider RPC: " + err.Error()}
		}
		if r == nil || r.IsError {
			return response{Error: "provider RPC: DC process listing failed"}
		}
		active, err := processSnapshot(nativeText(r))
		if err != nil {
			return response{Error: "handle state: " + err.Error()}
		}
		for _, id := range p.owned.list(q.Owner, "pid:") {
			if line, ok := active[id]; ok {
				lines = append(lines, line)
			}
		}
		if len(lines) == 0 {
			lines = append(lines, "No active sessions owned by this consumer.")
		}
	case "list_searches":
		present, err := p.searchSnapshot(ctx)
		if err != nil {
			return response{Error: "handle state: " + err.Error()}
		}
		for _, id := range p.owned.list(q.Owner, "search:") {
			if present[id] {
				lines = append(lines, "Session: "+id+" (status unverified; use get_more_search_results)")
			}
		}
		if len(lines) == 0 {
			lines = append(lines, "No retained searches owned by this consumer.")
		}
	}
	sort.Strings(lines)
	return response{Result: &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Join(lines, "\n")}}, Meta: mcp.Meta{"cloudpiercer/provider_generation": p.Generation}}}
}
