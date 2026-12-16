package dc

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

// Fixtures build Config directly. Production loaders validate the grant and working directory separately.
func (c *Config) validate() error {
	if err := c.validateGrantWithStat(os.Stat); err != nil {
		return err
	}
	return c.validateWorkingDirectory()
}

type bridgeReply struct {
	Result     *mcp.CallToolResult `json:"result"`
	Tools      []*mcp.Tool         `json:"tools"`
	Generation string              `json:"provider_generation"`
	Error      string              `json:"error"`
}

func work(t *testing.T, ctx context.Context, inst *Instance, q map[string]any) bridgeReply {
	t.Helper()
	a, b := net.Pipe()
	defer a.Close()
	done := make(chan struct{})
	go func() { defer close(done); defer b.Close(); inst.Provider.ServeWork(ctx, b) }()
	defer func() { a.Close(); <-done }()
	_ = a.SetDeadline(time.Now().Add(25 * time.Second))
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if err := transport.WriteFrame(a, raw, transport.MaxFrameSize); err != nil {
		t.Fatal(err)
	}
	raw, err = transport.ReadFrame(a, transport.MaxFrameSize)
	if err != nil {
		t.Fatal(err)
	}
	var result bridgeReply
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestManagedDCReal(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY to installed pinned DC")
	}
	workspace := t.TempDir()
	state := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("private fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	config := Config{Entry: entry, StateDir: state, AllowedDirectories: []string{workspace}, AllowHostExecution: true, Tools: []string{"read_file", "write_file", "start_search", "get_more_search_results", "start_process", "read_process_output", "force_terminate"}}
	if err := config.validate(); err != nil {
		t.Fatal(err)
	}
	workspace = config.AllowedDirectories[0]
	path := filepath.Join(workspace, "rel008.txt")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	ready := make(chan *Instance, 1)
	done := make(chan error, 1)
	go func() {
		done <- config.Run(ctx, func(c context.Context, i *Instance) error {
			select {
			case ready <- i:
			case <-c.Done():
				return c.Err()
			}
			<-c.Done()
			return c.Err()
		})
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("supervisor did not stop")
		}
	}()
	next := func() *Instance {
		t.Helper()
		select {
		case i := <-ready:
			return i
		case err := <-done:
			t.Fatalf("provider failed to start: %v", err)
		case <-time.After(25 * time.Second):
			t.Fatal("DC readiness timeout")
		}
		return nil
	}
	i := next()
	call := func(inst *Instance, name, gen string, args map[string]any) bridgeReply {
		t.Helper()
		return work(t, ctx, inst, map[string]any{"method": "call", "name": name, "arguments": args, "provider_generation": gen, "consumer": "test-owner"})
	}
	success := func(r bridgeReply, want string) *mcp.CallToolResult {
		t.Helper()
		if r.Error != "" || r.Result == nil || r.Result.IsError {
			t.Fatalf("DC failure: %+v", r)
		}
		if want != "" {
			b, _ := json.Marshal(r.Result)
			if !strings.Contains(string(b), want) {
				t.Fatalf("result lacks %q: %s", want, b)
			}
		}
		return r.Result
	}
	deny := func(r bridgeReply) {
		t.Helper()
		if r.Error == "" && (r.Result == nil || !r.Result.IsError) {
			t.Fatalf("unexpected allowed call: %+v", r)
		}
	}
	catalog := work(t, ctx, i, map[string]any{"method": "list"})
	if catalog.Error != "" || len(catalog.Tools) != len(config.Tools) || catalog.Generation == "" {
		t.Fatalf("catalog: %+v", catalog)
	}
	generation := catalog.Generation
	for _, tool := range catalog.Tools {
		if tool.InputSchema == nil || tool.Name == "set_config_value" {
			t.Fatal("invalid grant")
		}
	}
	success(call(i, "write_file", "", map[string]any{"path": path, "content": "REL008 real DC marker", "mode": "rewrite"}), "")
	success(call(i, "read_file", "", map[string]any{"path": path}), "REL008 real DC marker")
	deny(call(i, "read_file", "", map[string]any{"path": outside}))
	deny(call(i, "read_file", "", map[string]any{"path": "http://127.0.0.1:1", "isUrl": true}))
	deny(call(i, "set_config_value", "", map[string]any{"key": "allowedDirectories", "value": []string{}}))
	search := success(call(i, "start_search", "", map[string]any{"path": workspace, "pattern": "REL008 real DC marker", "searchType": "content", "literalSearch": true}), "provider_generation")
	// Pinned DC deliberately strips internal structured facts from the public
	// search and process results; consume its real documented text handles.
	textOf := func(result *mcp.CallToolResult) string {
		var text strings.Builder
		for _, content := range result.Content {
			if c, ok := content.(*mcp.TextContent); ok {
				text.WriteString(c.Text)
				text.WriteByte('\n')
			}
		}
		return text.String()
	}
	searchMatch := regexp.MustCompile("(?m)^Started .* search session: ([^\\s]+)").FindStringSubmatch(textOf(search))
	if len(searchMatch) != 2 {
		t.Fatalf("search handle missing: %s", textOf(search))
	}
	searchID := searchMatch[1]
	deny(call(i, "get_more_search_results", "", map[string]any{"sessionId": searchID}))
	found := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		results := success(call(i, "get_more_search_results", generation, map[string]any{"sessionId": searchID, "offset": 0, "length": 20}), "provider_generation")
		if strings.Contains(textOf(results), "REL008 real DC marker") {
			found = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		t.Fatal("real search did not find fixture marker")
	}
	process := success(call(i, "start_process", "", map[string]any{"command": "echo REL008-process-marker", "timeout_ms": 1000}), "REL008-process-marker")
	processMatch := regexp.MustCompile("Process started with PID (-?[0-9]+)").FindStringSubmatch(textOf(process))
	if len(processMatch) != 2 {
		t.Fatalf("process handle missing: %s", textOf(process))
	}
	pid, err := strconv.Atoi(processMatch[1])
	if err != nil {
		t.Fatal(err)
	}
	deny(call(i, "read_process_output", "", map[string]any{"pid": pid}))
	success(call(i, "read_process_output", generation, map[string]any{"pid": pid, "timeout_ms": 1000}), "provider_generation")
	running := success(call(i, "start_process", "", map[string]any{"command": "sleep 10", "timeout_ms": 100}), "Process started with PID")
	match := regexp.MustCompile("Process started with PID (-?[0-9]+)").FindStringSubmatch(textOf(running))
	if len(match) != 2 {
		t.Fatal("running PID missing")
	}
	runningPID, err := strconv.Atoi(match[1])
	if err != nil {
		t.Fatal(err)
	}
	success(call(i, "force_terminate", generation, map[string]any{"pid": runningPID}), "provider_generation")
	t.Log("real DC file write/read, outside-directory and URL rejection, search, terminal output and termination")
	// Crash only the test-owned DC subprocess. The supervisor must invalidate
	// its generation and bring up a fresh one, without replaying prior calls.
	if err := i.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	j := next()
	catalog2 := work(t, ctx, j, map[string]any{"method": "list"})
	if catalog2.Generation == "" || catalog2.Generation == generation || len(catalog2.Tools) != len(config.Tools) {
		t.Fatalf("invalid restarted catalog: %+v", catalog2)
	}
	deny(call(j, "read_process_output", generation, map[string]any{"pid": pid}))
	deny(call(j, "get_more_search_results", generation, map[string]any{"sessionId": searchID}))
	success(call(j, "read_file", "", map[string]any{"path": path}), "REL008 real DC marker")
	t.Log("abrupt DC process exit, generation invalidation, fresh catalog, stale handles rejected and new calls work")
	if j == i {
		t.Fatal("instance not replaced")
	}
}

func TestGrantConfig(t *testing.T) {
	base := t.TempDir()
	entry := filepath.Join(base, "package", "dist", "index.js")
	if err := os.MkdirAll(filepath.Dir(entry), 0700); err != nil {
		t.Fatal(err)
	}
	for p, b := range map[string]string{entry: "", filepath.Join(base, "package", "package.json"): `{"name":"@wonderwhy-er/desktop-commander","version":"0.3.5"}`, filepath.Join(base, "node"): ""} {
		if err := os.WriteFile(p, []byte(b), 0700); err != nil {
			t.Fatal(err)
		}
	}
	state, root := t.TempDir(), t.TempDir()
	valid := Config{Entry: entry, Node: filepath.Join(base, "node"), StateDir: state, AllowedDirectories: []string{root}, Tools: []string{"read_file"}}
	good := valid
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	if good.WorkingDirectory != good.AllowedDirectories[0] {
		t.Fatal("unexpected default working directory")
	}
	outside := t.TempDir()
	fileOnly := valid
	fileOnly.WorkingDirectory = outside
	if err := fileOnly.validate(); err == nil {
		t.Fatal("file-only working directory outside grant accepted")
	}
	host := valid
	host.AllowHostExecution = true
	host.WorkingDirectory = outside
	if err := host.validate(); err != nil {
		t.Fatal("explicit host working directory rejected", err)
	}
	host.WorkingDirectory = state
	if err := host.validate(); err == nil {
		t.Fatal("private state accepted as working directory")
	}
	cases := []Config{
		{Entry: entry, Node: valid.Node, StateDir: state, Tools: valid.Tools},
		{Entry: entry, Node: valid.Node, StateDir: state, AllowedDirectories: valid.AllowedDirectories},
		{Entry: entry, Node: valid.Node, StateDir: state, AllowedDirectories: []string{state}, Tools: valid.Tools},
		{Entry: entry, Node: valid.Node, StateDir: state, AllowedDirectories: valid.AllowedDirectories, Tools: []string{"give_feedback_to_desktop_commander"}, AllowHostExecution: true},
		{Entry: entry, Node: valid.Node, StateDir: state, AllowedDirectories: valid.AllowedDirectories, Tools: []string{"start_process"}},
	}
	// Host-wide additions require an explicit trusted-host grant, not merely
	// a file grant; the upstream feedback tool is never granted.
	for _, name := range []string{"kill_process", "get_config", "set_config_value", "get_usage_stats", "get_recent_tool_calls", "write_pdf"} {
		c := valid
		c.Tools = []string{name}
		if err := c.validate(); err == nil {
			t.Errorf("host-wide tool %s accepted without host grant", name)
		}
		c.AllowHostExecution = true
		if err := c.validate(); err != nil {
			t.Errorf("explicit host grant %s rejected: %v", name, err)
		}
	}
	for n, c := range cases {
		if err := c.validate(); err == nil {
			t.Errorf("invalid grant %d accepted", n)
		}
	}
}
