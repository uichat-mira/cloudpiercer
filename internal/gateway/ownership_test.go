package gateway

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNativeHandleOwnership(t *testing.T) {
	var o ownership
	result := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Process started with PID 42 (shell: sh)\nInitial output:\nProcess started with PID 99"}}}
	key, err := createdKey("start_process", result)
	if err != nil || key != "pid:42" {
		t.Fatalf("wrong header: %s %v", key, err)
	}
	if err := o.bind(key, "A"); err != nil {
		t.Fatal(err)
	}
	if o.check(key, "A") != nil || o.check(key, "B") == nil || o.check(key, "") == nil {
		t.Fatal("ownership check failed")
	}
	if err := o.bind(key, "B"); err == nil {
		t.Fatal("recycled handle admitted")
	}
	if o.check(key, "A") == nil || o.check(key, "B") == nil {
		t.Fatal("recycled handle still valid")
	}
	if _, err := handleKey("read_process_output", json.RawMessage(`{"PID":42}`)); err == nil {
		t.Fatal("accepted ambiguous native handle")
	}
	if _, err := createdKey("start_process", &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Output\nProcess started with PID 42"}}}); err == nil {
		t.Fatal("accepted output as trusted header")
	}
	o.markProcessUncertain()
	for _, name := range []string{"start_process", "read_process_output", "interact_with_process", "force_terminate", "list_sessions"} {
		if o.checkProcessState(name) == nil {
			t.Fatalf("uncertain PID allowed: %s", name)
		}
	}
	if o.checkProcessState("read_file") != nil || o.checkProcessState("start_search") != nil {
		t.Fatal("unrelated work blocked")
	}
}
func TestHandleCreationWaitIsCancelable(t *testing.T) {
	var o ownership
	a, err := o.enter(context.Background(), "read_process_output")
	if err != nil {
		t.Fatal(err)
	}
	defer a()
	b, err := o.enter(context.Background(), "interact_with_process")
	if err != nil {
		t.Fatal(err)
	}
	defer b()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if leave, err := o.enter(ctx, "start_process"); err == nil {
		leave()
		t.Fatal("canceled creation admitted")
	}
}

func TestSameOwnerRecycledPID(t *testing.T) {
	var o ownership
	for i := 0; i < 2; i++ {
		if err := o.bind("pid:42", "owner"); err != nil {
			t.Fatal(err)
		}
		if o.check("pid:42", "owner") != nil || o.check("pid:42", "other") == nil {
			t.Fatal("ownership changed")
		}
	}
}
