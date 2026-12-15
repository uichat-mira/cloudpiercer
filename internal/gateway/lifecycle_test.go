package gateway

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestSearchReclamationDoesNotRetireNativePIDs(t *testing.T) {
	var o ownership
	if err := o.bind("pid:42", "A"); err != nil {
		t.Fatal(err)
	}
	for i := range maxHandles {
		if err := o.reserve("search:"); err != nil {
			t.Fatal(err)
		}
		if err := o.bind(fmt.Sprintf("search:search_%d_123", i), "A"); err != nil {
			t.Fatal(err)
		}
		o.release("search:")
	}
	if o.reserve("search:") == nil {
		t.Fatal("search capacity exceeded")
	}
	if err := o.reserve("pid:"); err != nil {
		t.Fatal("search exhausted process capacity", err)
	}
	o.release("pid:")
	o.reconcileSearches(map[string]bool{"search_1_123": true})
	if o.check("search:search_0_123", "A") == nil || o.check("search:search_1_123", "B") == nil {
		t.Fatal("expired or foreign search accepted")
	}
	if o.check("search:search_1_123", "A") != nil || o.check("pid:42", "A") != nil {
		t.Fatal("unrelated ownership lost")
	}
	for i := range maxHandles {
		if err := o.reserve("search:"); err != nil {
			t.Fatal(err)
		}
		key := fmt.Sprintf("search:search_%d_456", maxHandles+i)
		if err := o.bind(key, "A"); err != nil {
			t.Fatal(err)
		}
		o.release("search:")
		o.forgetSearch(key)
	}
	if err := o.bind("pid:42", "B"); err == nil || o.check("pid:42", "A") == nil || o.check("pid:42", "B") == nil {
		t.Fatal("PID reuse admitted")
	}
}

func TestLifecycleSnapshots(t *testing.T) {
	p, err := processSnapshot("PID: 42, Blocked: false, Runtime: 2s\nPID: -1000 (node:local), Timeout: 30000ms")
	if err != nil || len(p) != 2 || p["42"] == "" || p["-1000"] == "" {
		t.Fatalf("process listing: %v %v", p, err)
	}
	for _, malformed := range []string{"", "PID: 42, Blocked: maybe, Runtime: 2s", "PID: 42, Blocked: false, Runtime: 2s\nPID: 42, Blocked: false, Runtime: 2s"} {
		if _, err := processSnapshot(malformed); err == nil {
			t.Fatal("accepted malformed process list")
		}
	}
	if p, err = processSnapshot("No active sessions"); err != nil || len(p) != 0 {
		t.Fatal("empty process snapshot")
	}
	s, err := searchPresence("Active Searches (1):\n\nSession: search_1_123\n  Pattern: \"x\nSession: search_2_123\n\"\n  Status: ✅ COMPLETED\n")
	if err != nil || !s["search_1_123"] || !s["search_2_123"] {
		t.Fatal("conservative presence parse", s, err)
	}
	var o ownership
	if err := o.bind("search:search_1_123", "A"); err != nil {
		t.Fatal(err)
	}
	o.reconcileSearches(s)
	if o.check("search:search_2_123", "A") == nil {
		t.Fatal("pattern created ownership")
	}
	if _, err := searchPresence("Error listing search sessions"); err == nil {
		t.Fatal("failure treated as empty")
	}
	if s, err := searchPresence("No active searches."); err != nil || len(s) != 0 {
		t.Fatal("empty search snapshot")
	}
}

func TestSearchSnapshotWaitCancelable(t *testing.T) {
	var o ownership
	release, err := o.enter(context.Background(), "start_search")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if leave, err := o.enter(ctx, "list_searches"); err == nil {
		leave()
		t.Fatal("snapshot raced search creation")
	}
	if leave, err := o.enter(context.Background(), "read_file"); err != nil {
		t.Fatal(err)
	} else {
		leave()
	}
}

func TestREL030RequestTimeout(t *testing.T) {
	for _, name := range []string{"start_process", "read_process_output", "interact_with_process"} {
		if got := requestTimeout(request{Method: "call", Name: name}); got != 65*time.Second {
			t.Fatalf("%s timeout: %s", name, got)
		}
	}
	for _, q := range []request{{Method: "call", Name: "read_file"}, {Method: "list", Name: "start_process"}} {
		if got := requestTimeout(q); got != 30*time.Second {
			t.Fatalf("%+v timeout: %s", q, got)
		}
	}
}
