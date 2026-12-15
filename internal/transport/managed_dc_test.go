package transport_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func TestManagedDCRegistry(t *testing.T) {
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if entry == "" {
		t.Skip("set CLOUDPIERCER_DC_ENTRY to installed pinned DC")
	}
	workspace, state := t.TempDir(), t.TempDir()
	cwd := filepath.Join(workspace, "rel029-cwd")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	temp, pathMarker := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("TEMP", temp)
	t.Setenv("TMP", temp)
	t.Setenv("CLOUDPIERCER_REL029_SECRET", "rel029-test-secret-not-inherited")
	executionPath := pathMarker + string(os.PathListSeparator) + os.Getenv("PATH")
	cfgFile := filepath.Join(t.TempDir(), "dc.json")
	cfgBytes, err := json.Marshal(dc.Config{Entry: entry, StateDir: state, AllowedDirectories: []string{workspace}, Tools: []string{"write_file", "read_file", "read_multiple_files", "start_process", "read_process_output", "force_terminate", "start_search", "get_more_search_results", "list_sessions", "list_searches"}, AllowHostExecution: true, WorkingDirectory: cwd, ExecutionPath: executionPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgFile, cfgBytes, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := dc.Load(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	sc, deviceCfg, pin := credentials(t)
	const token = "managed-dc-test"
	const tokenB = "managed-dc-test-b"
	registry, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "device", Principal: pin}}, []gateway.ConsumerGrant{{TokenHash: sha256.Sum256([]byte("Bearer " + token)), Devices: []string{"device"}}, {TokenHash: sha256.Sum256([]byte("Bearer " + tokenB)), Devices: []string{"device"}}})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := transport.NewServer(registry.TransportTLS(sc))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serverDone := make(chan error, 1)
	go func() { serverDone <- srv.Serve(ctx, l) }()
	defer func() {
		cancel()
		select {
		case <-serverDone:
		case <-time.After(5 * time.Second):
			t.Error("server leaked")
		}
	}()
	h := httptest.NewServer(registry.Handler(srv.Lookup, false, false))
	defer h.Close()
	d, err := transport.NewDevice(l.Addr().String(), deviceCfg)
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan *dc.Instance, 1)
	deviceDone := make(chan error, 1)
	go func() {
		deviceDone <- cfg.Run(ctx, func(gctx context.Context, inst *dc.Instance) error {
			select {
			case ready <- inst:
			case <-gctx.Done():
				return gctx.Err()
			}
			return d.Run(gctx, inst.Provider.ServeWork)
		})
	}()
	defer func() {
		cancel()
		select {
		case <-deviceDone:
		case <-time.After(10 * time.Second):
			t.Error("device leaked")
		}
	}()
	waitReady := func(previous *transport.Session) (*dc.Instance, *transport.Session) {
		t.Helper()
		var inst *dc.Instance
		select {
		case inst = <-ready:
		case <-time.After(25 * time.Second):
			t.Fatal("DC not ready")
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			if session, ok := srv.Lookup(pin); ok && session != previous {
				return inst, session
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("device did not register")
		return nil, nil
	}
	first, session := waitReady(nil)
	consumer := mcp.NewClient(&mcp.Implementation{Name: "managed-client", Version: "1"}, nil)
	client, err := consumer.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: h.URL, HTTPClient: &http.Client{Transport: registryBearer(token)}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	clientB, err := mcp.NewClient(&mcp.Implementation{Name: "consumer-B", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: h.URL, HTTPClient: &http.Client{Transport: registryBearer(tokenB)}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatal(err)
	}
	defer clientB.Close()
	call := func(name string, args map[string]any) (*mcp.CallToolResult, error) {
		return client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	}
	good := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		r, err := call(name, args)
		if err != nil || r == nil || r.IsError {
			body, _ := json.Marshal(r)
			t.Fatalf("%s: %s %v", name, body, err)
		}
		return r
	}
	invoke := func(name, gen string, args map[string]any) map[string]any {
		r := map[string]any{"device_id": "device", "name": name, "arguments": args}
		if gen != "" {
			r["provider_generation"] = gen
		}
		return r
	}
	catalog := func() string {
		t.Helper()
		r := good("list_device_tools", map[string]any{"device_id": "device"})
		gen, ok := r.Meta["cloudpiercer/provider_generation"].(string)
		if !ok || gen == "" {
			t.Fatal("missing generation")
		}
		if len(r.Content) != 1 {
			t.Fatal("expected a single catalog payload")
		}
		payload, ok := r.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatal("expected catalog text")
		}
		var tools []*mcp.Tool
		if err := json.Unmarshal([]byte(payload.Text), &tools); err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(tools))
		for _, tool := range tools {
			names = append(names, tool.Name)
			if tool.Name == "read_file" && (tool.Annotations == nil || !tool.Annotations.ReadOnlyHint) {
				t.Fatal("real DC read_file annotation lost during catalog routing")
			}
			if tool.Name == "write_file" && (tool.Annotations == nil || tool.Annotations.ReadOnlyHint || tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint) {
				t.Fatal("real DC write_file destructive annotation lost during catalog routing")
			}
		}
		want := slices.Clone(cfg.Tools)
		slices.Sort(names)
		slices.Sort(want)
		if !slices.Equal(names, want) {
			t.Fatalf("wrong granted catalog: got %v want %v", names, want)
		}
		return gen
	}
	gen := catalog()
	path := filepath.Join(cfg.AllowedDirectories[0], "fixture.txt")
	good("call_device_tool", invoke("write_file", "", map[string]any{"path": path, "content": "managed-registry-marker"}))
	read := func() {
		t.Helper()
		r := good("call_device_tool", invoke("read_file", "", map[string]any{"path": path}))
		b, _ := json.Marshal(r)
		if !strings.Contains(string(b), "managed-registry-marker") {
			t.Fatalf("unexpected %s", b)
		}
	}
	read()
	started := good("call_device_tool", invoke("start_process", "", map[string]any{"command": "echo managed-registry-process", "timeout_ms": 1000}))
	if started.Meta["cloudpiercer/provider_generation"] != gen {
		t.Fatal("handle generation not forwarded")
	}
	textOf := func(r *mcp.CallToolResult) string {
		var b strings.Builder
		for _, c := range r.Content {
			if v, ok := c.(*mcp.TextContent); ok {
				b.WriteString(v.Text)
				b.WriteByte('\n')
			}
		}
		return b.String()
	}
	// REL-029: the configured cwd and toolchain path reach an actual child
	// process, while temp storage is not the provider home and service secrets
	// are not inherited. Test markers are synthetic; no real credentials read.
	command := `pwd -P; printf 'CP_TEMP=%s\nCP_PATH=%s\nCP_HOME=%s\nCP_SECRET=%s\n' "$TMPDIR" "$PATH" "$HOME" "$CLOUDPIERCER_REL029_SECRET"; node --version; git --version`
	if runtime.GOOS == "windows" {
		command = `Write-Output (Get-Location).Path; Write-Output ('CP_TEMP=' + $env:TEMP); Write-Output ('CP_PATH=' + $env:PATH); Write-Output ('CP_HOME=' + $env:USERPROFILE); Write-Output ('CP_SECRET=' + $env:CLOUDPIERCER_REL029_SECRET); node --version; git --version`
	}
	environment := good("call_device_tool", invoke("start_process", "", map[string]any{"command": command, "timeout_ms": 10000}))
	gotEnvironment := textOf(environment)
	if !strings.Contains(gotEnvironment, cfg.WorkingDirectory) || !strings.Contains(gotEnvironment, "CP_TEMP="+temp) || !strings.Contains(gotEnvironment, pathMarker) || !strings.Contains(gotEnvironment, "CP_HOME="+cfg.StateDir) || strings.Contains(gotEnvironment, "rel029-test-secret-not-inherited") || !strings.Contains(gotEnvironment, "git version") || !regexp.MustCompile("(?m)^v[0-9]+[.][0-9]+").MatchString(gotEnvironment) {
		t.Fatalf("configured native child environment not observed: %s", gotEnvironment)
	}
	t.Log("REL-029: actual child cwd, configured PATH, OS temp, private DC home, Git/Node and synthetic secret exclusion verified")
	// REL-028: routing/authorization failures have their own origin, while
	// actual DC tool failures preserve the native MCP result and explanation.
	assertRejected := func(args map[string]any, marker string) {
		t.Helper()
		r, err := call("call_device_tool", args)
		if err == nil || !strings.Contains(err.Error(), marker) {
			t.Fatalf("expected %q rejection, got %v %v", marker, r, err)
		}
	}
	assertRejected(invoke("get_config", "", map[string]any{}), "authorization: tool not authorized")
	assertRejected(map[string]any{"device_id": "ungranted", "name": "read_file", "arguments": map[string]any{"path": path}}, "authorization: device not authorized")
	assertRejected(invoke("read_file", "", map[string]any{"path": path, "isUrl": true}), "local grant check:")
	assertRejected(invoke("read_process_output", "stale", map[string]any{"pid": 1}), "handle: missing or stale provider generation")
	assertNativeFailure := func(name string, args map[string]any) string {
		t.Helper()
		native, err := first.Provider.Session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || native == nil || !native.IsError {
			t.Fatalf("expected native tool failure: %v %v", native, err)
		}
		routed, err := call("call_device_tool", invoke(name, "", args))
		if err != nil || routed == nil || !routed.IsError || textOf(routed) != textOf(native) {
			t.Fatalf("native tool failure changed: %v %v", routed, err)
		}
		return textOf(routed)
	}
	assertNativeFailure("read_file", map[string]any{"path": filepath.Join(cfg.AllowedDirectories[0], "absent-fixture.txt")})
	outside := filepath.Join(t.TempDir(), "outside-fixture.txt")
	if err := os.WriteFile(outside, []byte("outside marker"), 0600); err != nil {
		t.Fatal(err)
	}
	assertNativeFailure("read_file", map[string]any{"path": outside})
	if runtime.GOOS == "darwin" {
		got := assertNativeFailure("start_process", map[string]any{"command": "printf '%s\\n' ./*.txt(N)", "shell": "/bin/zsh", "timeout_ms": 1000})
		if !strings.Contains(got, "the check for blocked commands failed") {
			t.Fatalf("expected pinned upstream checker failure, got %q", got)
		}
	}
	t.Log("REL-028: native DC errors unchanged; device/tool/local grant and stale handle errors distinguishable")
	match := regexp.MustCompile("Process started with PID (-?[0-9]+)").FindStringSubmatch(textOf(started))
	if len(match) != 2 {
		t.Fatal("missing process handle")
	}
	pid, err := strconv.Atoi(match[1])
	if err != nil {
		t.Fatal(err)
	}
	denyB := func(name string, arguments map[string]any) {
		t.Helper()
		r, err := clientB.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: invoke(name, gen, arguments)})
		if err == nil && (r == nil || !r.IsError) {
			t.Fatalf("consumer B accessed A handle: %s", name)
		}
	}
	denyB("read_process_output", map[string]any{"pid": pid})
	denyB("force_terminate", map[string]any{"pid": pid})
	good("call_device_tool", invoke("read_process_output", gen, map[string]any{"pid": pid, "timeout_ms": 100}))
	ended := textOf(good("call_device_tool", invoke("list_sessions", "", map[string]any{})))
	if strings.Contains(ended, fmt.Sprintf("PID: %d,", pid)) {
		t.Fatalf("completed process reported active: %s", ended)
	}
	// A live terminal is visible only to its authenticated owner.
	longCommand := "sleep 15"
	if runtime.GOOS == "windows" {
		longCommand = "Start-Sleep -Seconds 15"
	}
	active := good("call_device_tool", invoke("start_process", "", map[string]any{"command": longCommand, "timeout_ms": 100}))
	activeMatch := regexp.MustCompile("Process started with PID (-?[0-9]+)").FindStringSubmatch(textOf(active))
	if len(activeMatch) != 2 {
		t.Fatal("missing live process handle")
	}
	activePID, err := strconv.Atoi(activeMatch[1])
	if err != nil {
		t.Fatal(err)
	}
	activeList := textOf(good("call_device_tool", invoke("list_sessions", "", map[string]any{})))
	if !strings.Contains(activeList, fmt.Sprintf("PID: %d,", activePID)) {
		t.Fatalf("live process absent: %s", activeList)
	}
	denyB("force_terminate", map[string]any{"pid": activePID})
	good("call_device_tool", invoke("force_terminate", gen, map[string]any{"pid": activePID}))
	// The provider may report termination before removing the session map entry.
	for deadline := time.Now().Add(3 * time.Second); ; {
		list := textOf(good("call_device_tool", invoke("list_sessions", "", map[string]any{})))
		if !strings.Contains(list, fmt.Sprintf("PID: %d,", activePID)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("terminated process remains active: %s", list)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Log("REL-030: real DC active, completed and terminated process listing verified")

	search := good("call_device_tool", invoke("start_search", "", map[string]any{"path": cfg.AllowedDirectories[0], "pattern": "managed-registry-marker", "searchType": "content"}))
	sm := regexp.MustCompile("(?m)^Started .* search session: ([^\\s]+)").FindStringSubmatch(textOf(search))
	if len(sm) != 2 {
		t.Fatal("missing search handle")
	}
	denyB("get_more_search_results", map[string]any{"sessionId": sm[1]})
	good("call_device_tool", invoke("get_more_search_results", gen, map[string]any{"sessionId": sm[1]}))
	searchList := textOf(good("call_device_tool", invoke("list_searches", "", map[string]any{})))
	if !strings.Contains(searchList, "Session: "+sm[1]) {
		t.Fatalf("owned search absent: %s", searchList)
	}
	large := filepath.Join(workspace, "rel030-large.txt")
	payload := strings.Repeat(strings.Repeat("a", 4095)+"\n", 256)
	if err := os.WriteFile(large, []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
	startLarge := time.Now()
	largeResult := textOf(good("call_device_tool", invoke("read_file", "", map[string]any{"path": large, "length": 256})))
	if strings.Count(largeResult, strings.Repeat("a", 4095)) != 256 {
		t.Fatalf("large read incomplete: result length %d", len(largeResult))
	}
	t.Logf("REL-030: real DC %d-byte text fixture read in %s", len(payload), time.Since(startLarge))
	if os.Getenv("CLOUDPIERCER_REL030_LARGE") == "1" {
		bigPayload := strings.Repeat(strings.Repeat("b", 8191)+"\n", 640)
		if err := os.WriteFile(large, []byte(bigPayload), 0600); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		big := textOf(good("call_device_tool", invoke("read_file", "", map[string]any{"path": large, "length": 640})))
		if strings.Count(big, strings.Repeat("b", 8191)) != 640 {
			t.Fatalf("large read incomplete: %d bytes", len(big))
		}
		t.Logf("REL-030: %d-byte real DC result in %s", len(bigPayload), time.Since(start))
		if catalog() != gen {
			t.Fatal("large result restarted provider")
		}
		read()
		// Exercise independent consumers in parallel, not a synthetic transport.
		var largeWG sync.WaitGroup
		startParallel := time.Now()
		var memBefore, memAfter runtime.MemStats
		runtime.ReadMemStats(&memBefore)
		for _, c := range []*mcp.ClientSession{client, clientB} {
			largeWG.Add(1)
			go func(c *mcp.ClientSession) {
				defer largeWG.Done()
				result, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: invoke("read_file", "", map[string]any{"path": large, "length": 640})})
				if err != nil || result == nil || result.IsError || strings.Count(textOf(result), strings.Repeat("b", 8191)) != 640 {
					t.Errorf("parallel 5 MiB read failed: %v", err)
				}
			}(c)
		}
		largeWG.Wait()
		runtime.ReadMemStats(&memAfter)
		t.Logf("REL-030: two concurrent 5 MiB results in %s; Go test process heap snapshots %d -> %d bytes", time.Since(startParallel), memBefore.HeapAlloc, memAfter.HeapAlloc)
		oversized := strings.Repeat(strings.Repeat("c", 16383)+"\n", 576)
		largeA, largeB := filepath.Join(workspace, "rel030-large-a.txt"), filepath.Join(workspace, "rel030-large-b.txt")
		for _, path := range []string{largeA, largeB} {
			if err := os.WriteFile(path, []byte(oversized), 0600); err != nil {
				t.Fatal(err)
			}
		}
		r, err := call("call_device_tool", invoke("read_multiple_files", "", map[string]any{"paths": []string{largeA, largeB}}))
		if err == nil || !strings.Contains(err.Error(), "16 MiB result limit") {
			t.Fatalf("expected explicit result-limit rejection: error %v, result present %t", err, r != nil)
		}
		if catalog() != gen {
			t.Fatal("oversized result restarted shared provider")
		}
		read()
		t.Logf("REL-030: %d-byte aggregate native result rejected locally; provider generation and unrelated reads preserved", 2*len(oversized))

	}
	if os.Getenv("CLOUDPIERCER_REL030_LONG") == "1" {
		command := "sleep 34; echo rel030-long-complete"
		if runtime.GOOS == "windows" {
			command = "Start-Sleep -Seconds 34; Write-Output rel030-long-complete"
		}
		proc := good("call_device_tool", invoke("start_process", "", map[string]any{"command": command, "timeout_ms": 100}))
		match := regexp.MustCompile("Process started with PID (-?[0-9]+)").FindStringSubmatch(textOf(proc))
		if len(match) != 2 {
			t.Fatal("missing long process PID")
		}
		id, err := strconv.Atoi(match[1])
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		output := textOf(good("call_device_tool", invoke("read_process_output", gen, map[string]any{"pid": id, "timeout_ms": 40000})))
		elapsed := time.Since(start)
		if !strings.Contains(output, "rel030-long-complete") || elapsed < 30*time.Second {
			t.Fatalf("long operation not exercised: %s in %s", output, elapsed)
		}
		t.Logf("REL-030: actual long terminal wait %s", elapsed)
		if catalog() != gen {
			t.Fatal("long wait restarted provider")
		}
	}

	for _, name := range []string{"list_sessions", "list_searches"} {
		r, err := clientB.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: invoke(name, "", map[string]any{})})
		if err != nil || r == nil || r.IsError {
			t.Fatalf("list: %v %v", r, err)
		}
		if strings.Contains(textOf(r), sm[1]) || strings.Contains(textOf(r), strconv.Itoa(pid)) {
			t.Fatal("foreign handle leaked")
		}
	}
	// Both clients exercise the same real DC provider at the same time.
	var wg sync.WaitGroup
	for _, c := range []*mcp.ClientSession{client, clientB} {
		wg.Add(1)
		go func(c *mcp.ClientSession) {
			defer wg.Done()
			for range 3 {
				r, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: invoke("read_file", "", map[string]any{"path": path})})
				if err != nil || r == nil || r.IsError || !strings.Contains(textOf(r), "managed-registry-marker") {
					t.Errorf("concurrent read: %v %v", r, err)
					return
				}
			}
		}(c)
	}
	wg.Wait()
	t.Log("distinct consumer credentials, concurrent real DC calls and foreign process/search handles rejected")
	if err := first.Provider.Session.Close(); err != nil {
		t.Logf("DC stdio close: %v", err)
	}
	_, _ = waitReady(session)
	newGen := catalog()
	if gen == newGen {
		t.Fatal("generation unchanged")
	}
	r, err := call("call_device_tool", invoke("read_process_output", gen, map[string]any{"pid": pid}))
	if err == nil && (r == nil || !r.IsError) {
		t.Fatal("stale generation accepted")
	}
	read()
	t.Log("managed DC through actual MCP SDK, mTLS work streams, authorized registry, generation forwarding and reconnect")
}
