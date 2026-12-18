package gateway

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestUnknownNativeStartIsLocal(t *testing.T) {
	ctx := t.Context()
	impl := &mcp.Implementation{Name: "test", Version: "1"}
	srv := mcp.NewServer(impl, nil)
	var calls atomic.Int32
	srv.AddTool(&mcp.Tool{Name: "start_process", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		text := "missing header"
		switch calls.Add(1) {
		case 2:
			return nil, context.DeadlineExceeded
		case 3:
			text = "Process started with PID 4294967299 (shell: sh)"
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
	})
	a, b := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(impl, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	p := &Provider{RetainedProcessIDs: func() map[int]bool { return nil }, Session: cs, Generation: "g", Allowed: map[string]bool{"start_process": true}}
	if err := p.owned.bind("pid:4294967297", "A"); err != nil {
		t.Fatal(err)
	}
	q := request{Method: "call", Owner: "A", Name: "start_process", Arguments: json.RawMessage("{}")}
	if got := p.handle(ctx, q, nil); !strings.Contains(got.Error, "handle creation") {
		t.Fatal(got.Error)
	}
	if got := p.handle(ctx, q, nil); !strings.Contains(got.Error, "outcome unknown") {
		t.Fatal("RPC failure was not surfaced", got.Error)
	}
	q.Owner = "B"
	if got := p.handle(ctx, q, nil); got.Error != "" {
		t.Fatal(got.Error)
	}
	if calls.Load() != 3 || p.owned.check("pid:4294967297", "A") != nil || p.owned.check("pid:4294967299", "B") != nil || p.owned.check("pid:4294967299", "A") == nil {
		t.Fatal("replay or ownership violation")
	}
}

func TestNativeReclaimsOnlyEvictedSessions(t *testing.T) {
	var o ownership
	for i := 1; i <= maxHandles; i++ {
		if err := o.bind("pid:"+strconv.Itoa(i), "A"); err != nil {
			t.Fatal(err)
		}
	}
	if o.reserve("pid:") == nil {
		t.Fatal("missing capacity check")
	}
	o.pruneProcesses(func() map[int]bool { return map[int]bool{2: true} })
	if o.check("pid:1", "A") == nil || o.check("pid:2", "A") != nil || o.check("pid:2", "B") == nil {
		t.Fatal("invalid snapshot reconciliation")
	}
	if err := o.reserve("pid:"); err != nil {
		t.Fatal(err)
	}
	o.release("pid:")
}
