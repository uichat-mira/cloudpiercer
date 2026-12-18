//go:build linux || darwin || windows

package transport_test

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/localprovider"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

// Actual candidate runtime, SDK, mTLS reverse streams, authenticated
// gateway and OS files; no Node or mocked local tool implementations.
func TestNativeDeviceRegistry(t *testing.T)   { testNativeDeviceRegistry(t, false) }
func TestNativeTerminalRegistry(t *testing.T) { testNativeDeviceRegistry(t, true) }

func testNativeDeviceRegistry(t *testing.T, host bool) {
	if os.Geteuid() == 0 {
		t.Skip("candidate Device requires a normal OS user")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seed := func(name, data string) string {
		t.Helper()
		p := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	state, work := filepath.Join(base, "state"), filepath.Join(base, "work")
	cwd := filepath.Join(work, "nested")
	for _, dir := range []string{state, cwd} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Standalone native candidate must not require even inert installation metadata.
	marker := seed("private/marker", "private-canary")
	names := []string{"read_file", "write_file", "edit_block", "start_search", "get_more_search_results", "list_searches", "stop_search"}
	if host {
		names = append(names, "start_process", "read_process_output", "interact_with_process", "force_terminate", "list_sessions", "list_processes", "read_multiple_files", "create_directory", "move_file", "list_directory", "get_file_info")
	}
	t.Setenv("CP_NATIVE_PRIVATE_CANARY", "must-not-be-inherited")
	// Simulate the launching user's HOME inside the disposable grant.
	t.Setenv("HOME", cwd)
	t.Setenv("USERPROFILE", cwd)
	config, err := json.Marshal(dc.Config{StateDir: state, AllowedDirectories: []string{work}, WorkingDirectory: cwd, Tools: names, AllowHostExecution: host})
	if err != nil {
		t.Fatal(err)
	}
	cfg := seed("config.json", string(config))
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	sc, tlsConfigs, pins := multiCredentials(t, 2)
	devTLS, pin := tlsConfigs[0], pins[0]
	const tokenA = "native-A"
	const tokenB = "native-B"
	reg, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "native", Principal: pin}, {ID: "private-device", Principal: pins[1]}}, []gateway.ConsumerGrant{
		{TokenHash: sha256.Sum256([]byte("Bearer " + tokenA)), Devices: []string{"native"}},
		{TokenHash: sha256.Sum256([]byte("Bearer " + tokenB)), Devices: []string{"native"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := transport.NewServer(reg.TransportTLS(sc))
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
	h := httptest.NewServer(reg.Handler(srv.Lookup, false, false))
	defer h.Close()
	d, err := transport.NewDevice(l.Addr().String(), devTLS)
	if err != nil {
		t.Fatal(err)
	}
	// Opt-in uses the actual built CLI and fixture credentials; ordinary
	// cross-platform CI still executes the identical native runtime in-process.
	binary := os.Getenv("CP_NATIVE_DEVICE_BIN")
	var cliArgs []string
	if binary != "" {
		if !filepath.IsAbs(binary) {
			t.Fatal("absolute CP_NATIVE_DEVICE_BIN required")
		}
		cert := devTLS.Certificates[0]
		key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
		if err != nil {
			t.Fatal(err)
		}
		certFile := seed("private/device.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})))
		caFile := seed("private/ca.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[1]})))
		keyFile := seed("private/device.key", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})))
		cliArgs = []string{"device", "-native-provider", "-dc-config", cfg, "-connect", l.Addr().String(), "-cert", certFile, "-key", keyFile, "-ca", caFile}
	}
	start := func() (*transport.Session, func()) {
		t.Helper()
		runCtx, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		if binary == "" {
			go func() { done <- localprovider.RunDevice(runCtx, d, cfg, marker) }()
		} else {
			// Graceful interrupt is supported by the standalone Unix test
			// host; Windows runtime coverage remains the default CI path.
			if runtime.GOOS == "windows" {
				stop()
				t.Fatal("standalone CLI smoke requires a Unix test host")
			}
			cmd := exec.CommandContext(runCtx, binary, cliArgs...)
			cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
			cmd.WaitDelay = 10 * time.Second
			log, err := os.CreateTemp(base, "candidate-*.log")
			if err != nil {
				stop()
				t.Fatal(err)
			}
			cmd.Stdout, cmd.Stderr = log, log
			if err := cmd.Start(); err != nil {
				log.Close()
				stop()
				t.Fatal(err)
			}
			go func() { err := cmd.Wait(); log.Close(); done <- err }()
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			select {
			case err := <-done:
				stop()
				t.Fatalf("candidate exited before ready: %v", err)
			default:
			}
			if s, ok := srv.Lookup(pin); ok {
				return s, func() {
					stop()
					select {
					case err := <-done:
						if err != nil && !errors.Is(err, context.Canceled) {
							t.Error(err)
						}
					case <-time.After(10 * time.Second):
						t.Error("candidate leaked")
					}
					for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
						if _, ok := srv.Lookup(pin); !ok {
							return
						}
						time.Sleep(10 * time.Millisecond)
					}
					t.Error("candidate transport still registered")
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		stop()
		t.Fatal("candidate not ready")
		return nil, nil
	}
	session, stop := start()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	progressA, progressB := make(chan *mcp.ProgressNotificationParams, 8), make(chan *mcp.ProgressNotificationParams, 8)
	client := func(token string, progress chan *mcp.ProgressNotificationParams) *mcp.ClientSession {
		t.Helper()
		c, err := mcp.NewClient(&mcp.Implementation{Name: "native-consumer", Version: "1"}, &mcp.ClientOptions{ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) { progress <- r.Params }}).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: h.URL, HTTPClient: &http.Client{Transport: registryBearer(token)}, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	a, b := client(tokenA, progressA), client(tokenB, progressB)
	call := func(c *mcp.ClientSession, tool, gen string, args map[string]any) (*mcp.CallToolResult, error) {
		p := map[string]any{"device_id": "native", "name": tool, "arguments": args}
		if gen != "" {
			p["provider_generation"] = gen
		}
		return c.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: p})
	}
	good := func(c *mcp.ClientSession, tool, gen string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		r, e := call(c, tool, gen, args)
		if e != nil || r == nil || r.IsError {
			t.Fatalf("%s: %v %v", tool, r, e)
		}
		return r
	}
	denied := func(c *mcp.ClientSession, tool, gen string, args map[string]any) {
		t.Helper()
		r, e := call(c, tool, gen, args)
		if e == nil && (r == nil || !r.IsError) {
			t.Fatalf("%s unexpectedly admitted: %v", tool, r)
		}
		if r != nil {
			raw, _ := json.Marshal(r)
			if strings.Contains(string(raw), "private-canary") {
				t.Fatal("protected content leaked")
			}
		}
	}
	txt := func(r *mcp.CallToolResult) string {
		t.Helper()
		if len(r.Content) == 0 {
			t.Fatal("missing result")
		}
		return r.Content[0].(*mcp.TextContent).Text
	}
	var frozen struct{ Tools []map[string]any }
	data, err := os.ReadFile("../../docs/evidence/rel014/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &frozen); err != nil {
		t.Fatal(err)
	}
	catalog := func(c *mcp.ClientSession) string {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: "list_device_tools", Arguments: map[string]any{"device_id": "native"}})
		if e != nil || r == nil || r.IsError {
			t.Fatal(r, e)
		}
		var tools []*mcp.Tool
		if err := json.Unmarshal([]byte(txt(r)), &tools); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, v := range tools {
			got = append(got, v.Name)
			if v.InputSchema == nil {
				t.Fatal("missing schema")
			}
			encoded, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var live map[string]any
			if err := json.Unmarshal(encoded, &live); err != nil {
				t.Fatal(err)
			}
			delete(live, "description")
			hints := live["annotations"].(map[string]any)
			if hints["idempotentHint"] != false {
				t.Fatal("unexpected SDK annotation", v.Name, hints)
			}
			delete(hints, "idempotentHint")
			if v.Name == "read_file" || v.Name == "write_file" {
				props := live["inputSchema"].(map[string]any)["properties"].(map[string]any)
				if !reflect.DeepEqual(props["encoding"], map[string]any{"type": "string", "enum": []any{"base64"}, "description": "Explicit complete-file Base64 byte mode; omit for original text behavior."}) {
					t.Fatal("byte mode schema drift", props)
				}
				delete(props, "encoding")
			}
			i := slices.IndexFunc(frozen.Tools, func(x map[string]any) bool { return x["name"] == v.Name })
			if i < 0 || !reflect.DeepEqual(live, frozen.Tools[i]) {
				t.Fatal("frozen schema drift", v.Name, live)
			}
		}
		want := slices.Clone(names)
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatal(got, want)
		}
		gen, ok := r.Meta["cloudpiercer/provider_generation"].(string)
		if !ok || gen == "" {
			t.Fatal("missing generation")
		}
		return gen
	}
	for _, c := range []*mcp.ClientSession{a, b} {
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: "list_devices", Arguments: map[string]any{}})
		if e != nil || r == nil || r.IsError {
			t.Fatal(r, e)
		}
		var items []map[string]any
		if e := json.Unmarshal([]byte(txt(r)), &items); e != nil || !reflect.DeepEqual(items, []map[string]any{{"device_id": "native", "online": true, "name": "设备 native", "os": "", "arch": ""}}) {
			t.Fatal("device discovery leaked or changed", items, e)
		}
		r, e = c.CallTool(ctx, &mcp.CallToolParams{Name: "list_device_tools", Arguments: map[string]any{"device_id": "private-device"}})
		if e == nil && r != nil && !r.IsError {
			t.Fatal("foreign device tools admitted")
		}
	}
	gen := catalog(a)
	if catalog(b) != gen {
		t.Fatal("not a shared provider generation")
	}
	path := filepath.Join(cwd, "fixture.txt")
	good(a, "write_file", "", map[string]any{"path": "fixture.txt", "content": "native-marker"})
	if raw, e := os.ReadFile(path); e != nil || string(raw) != "native-marker" {
		t.Fatal(string(raw), e)
	}
	good(a, "edit_block", "", map[string]any{"file_path": path, "old_string": "native-marker", "new_string": "edited-marker"})
	if got := txt(good(a, "read_file", "", map[string]any{"path": path})); !strings.Contains(got, "edited-marker") {
		t.Fatal(got)
	}
	if got := txt(good(a, "read_file", "", map[string]any{"path": "~/fixture.txt"})); !strings.Contains(got, "edited-marker") {
		t.Fatal("launch HOME not used", got)
	}
	denied(a, "read_file", "", map[string]any{"path": marker})
	if !host {
		denied(a, "move_file", "", map[string]any{"source": path, "destination": path + ".moved"})
		denied(a, "start_process", "", map[string]any{"command": "echo ungranted", "timeout_ms": 1000})
	} else {
		denied(a, "get_config", "", map[string]any{})
		dir := filepath.Join(cwd, "sub")
		good(a, "create_directory", "", map[string]any{"path": dir})
		if st, e := os.Stat(dir); e != nil || !st.IsDir() {
			t.Fatal(st, e)
		}
		rawFile := filepath.Join(dir, "data.bin")
		good(a, "write_file", "", map[string]any{"path": rawFile, "content": "AP8NCg==", "encoding": "base64"})
		if raw, e := os.ReadFile(rawFile); e != nil || !slices.Equal(raw, []byte{0, 255, 13, 10}) {
			t.Fatal(raw, e)
		}
		var decoded map[string]any
		if e := json.Unmarshal([]byte(txt(good(a, "read_file", "", map[string]any{"path": rawFile, "encoding": "base64"}))), &decoded); e != nil || decoded["data"] != "AP8NCg==" || decoded["size"] != float64(4) {
			t.Fatal(decoded, e)
		}
		moved := filepath.Join(dir, "moved.bin")
		good(a, "move_file", "", map[string]any{"source": rawFile, "destination": moved})
		if _, e := os.Stat(rawFile); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("move source retained", e)
		}
		if raw, e := os.ReadFile(moved); e != nil || !slices.Equal(raw, []byte{0, 255, 13, 10}) {
			t.Fatal(raw, e)
		}
		if got := txt(good(a, "list_directory", "", map[string]any{"path": dir})); !strings.Contains(got, "moved.bin") {
			t.Fatal(got)
		}
		if got := txt(good(a, "get_file_info", "", map[string]any{"path": moved})); !strings.Contains(got, "4") {
			t.Fatal(got)
		}
		batch := good(a, "read_multiple_files", "", map[string]any{"paths": []string{path, filepath.Join(dir, "missing.txt")}})
		if len(batch.Content) < 2 || !strings.Contains(batch.Content[1].(*mcp.TextContent).Text, "edited-marker") {
			t.Fatal(batch)
		}
		// An exact miss remains read-only.
		good(a, "edit_block", "", map[string]any{"file_path": path, "old_string": "edited-markeX", "new_string": "changed"})
		if raw, e := os.ReadFile(path); e != nil || string(raw) != "edited-marker" {
			t.Fatal(raw, e)
		}
		denied(a, "read_file", "", map[string]any{"path": filepath.Join(dir, "missing.txt")})
	}
	r := good(a, "start_search", "", map[string]any{"path": work, "pattern": "fixture.txt", "searchType": "files", "literalSearch": true})
	first, _, _ := strings.Cut(txt(r), "\n")
	id := strings.TrimPrefix(first, "Started file search session: ")
	if !strings.HasPrefix(id, "search_") {
		t.Fatal(first)
	}
	if r.Meta["cloudpiercer/provider_generation"] != gen {
		t.Fatal("missing handle generation")
	}
	page := map[string]any{"sessionId": id, "offset": 0, "length": 10}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if text := txt(good(a, "get_more_search_results", gen, page)); strings.Contains(text, "fixture.txt") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("search never returned the fixture")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(txt(good(a, "list_searches", "", map[string]any{})), id) {
		t.Fatal("owner cannot list")
	}
	if strings.Contains(txt(good(b, "list_searches", "", map[string]any{})), id) {
		t.Fatal("foreign search listed")
	}
	denied(b, "get_more_search_results", gen, page)
	denied(a, "get_more_search_results", "", page)
	good(a, "stop_search", gen, map[string]any{"sessionId": id})
	var pid int
	if host {
		shell, command, sleeper := "/bin/sh", "printf '>>> '; IFS= read -r line; printf 'reply:%s\\n>>> ' \"$line\"; IFS= read -r line; printf 'reply:%s\\n' \"$line\"; exit 7", "sleep 30"
		if runtime.GOOS == "windows" {
			shell = "powershell.exe"
			command = "[Console]::Write('>>> '); $line=[Console]::ReadLine(); [Console]::WriteLine('reply:'+$line); [Console]::Write('>>> '); $line=[Console]::ReadLine(); [Console]::WriteLine('reply:'+$line); exit 7"
			sleeper = "[Threading.Thread]::Sleep(30000)"
		}
		var osPID int
		startProcess := func(command string, wait int) int {
			t.Helper()
			r := good(a, "start_process", "", map[string]any{"shell": shell, "command": command, "timeout_ms": wait})
			var pid int
			if _, e := fmt.Sscanf(txt(r), "Process started with PID %d", &pid); e != nil || pid <= 0 {
				t.Fatal(txt(r), e)
			}
			_, suffix, ok := strings.Cut(txt(r), "OS PID: ")
			if _, err := fmt.Sscanf(suffix, "%d", &osPID); !ok || err != nil || osPID <= 0 || pid == osPID {
				t.Fatal("missing independent OS PID", txt(r))
			}
			if r.Meta["cloudpiercer/provider_generation"] != gen {
				t.Fatal("missing process generation")
			}
			return pid
		}
		// Confirm the real shell cwd and that ambient service credentials
		// are not inherited. The fixture canary must never reach the child.
		if runtime.GOOS == "windows" {
			command = "[Console]::WriteLine([IO.File]::ReadAllText('fixture.txt')); if ($env:CP_NATIVE_PRIVATE_CANARY) { [Console]::WriteLine('private-env-leaked') }; " + command
		} else {
			command = "cat fixture.txt; printf '\\n'; if [ -n \"$CP_NATIVE_PRIVATE_CANARY\" ]; then printf 'private-env-leaked\\n'; fi; " + command
		}
		pid = startProcess(command, 4000)
		key := map[string]any{"pid": pid}
		if !strings.Contains(txt(good(a, "list_sessions", "", map[string]any{})), fmt.Sprintf("PID: %d,", pid)) {
			t.Fatal("active session missing")
		}
		if strings.Contains(txt(good(b, "list_sessions", "", map[string]any{})), fmt.Sprintf("PID: %d,", pid)) {
			t.Fatal("foreign session visible")
		}
		if !strings.Contains(txt(good(a, "list_processes", "", map[string]any{})), fmt.Sprintf("PID: %d,", osPID)) {
			t.Fatal("OS process missing")
		}
		denied(b, "read_process_output", gen, key)
		denied(b, "interact_with_process", gen, map[string]any{"pid": pid, "input": "foreign"})
		denied(b, "force_terminate", gen, key)
		denied(a, "read_process_output", "", key)
		// Cancel only after the OS child has run. The other consumer must
		// still start work and the original interactive shell must survive.
		probe := "printf x >> launch-marker; sleep 12"
		independent := "echo independent"
		if runtime.GOOS == "windows" {
			probe = "[IO.File]::AppendAllText('launch-marker','x'); [Threading.Thread]::Sleep(12000)"
			independent = "[Console]::WriteLine('independent')"
		}
		startCtx, cancelStart := context.WithCancel(ctx)
		defer cancelStart()
		canceled := make(chan error, 1)
		go func() {
			_, e := b.CallTool(startCtx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": "native", "name": "start_process", "arguments": map[string]any{"shell": shell, "command": probe, "timeout_ms": 20000}}})
			canceled <- e
		}()
		markerPath := filepath.Join(cwd, "launch-marker")
		for deadline := time.Now().Add(8 * time.Second); ; {
			if data, _ := os.ReadFile(markerPath); string(data) == "x" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("unacknowledged child never started")
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancelStart()
		select {
		case e := <-canceled:
			if !errors.Is(e, context.Canceled) {
				t.Fatalf("expected canceled start: %v", e)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("cancellation did not return")
		}
		fresh := startProcess(independent, 3000)
		if got := txt(good(a, "read_process_output", gen, map[string]any{"pid": fresh, "offset": -10})); !strings.Contains(got, "independent") {
			t.Fatal(got)
		}
		denied(b, "read_process_output", gen, map[string]any{"pid": fresh})
		if data, e := os.ReadFile(markerPath); e != nil || string(data) != "x" {
			t.Fatal("unexpected launch count", string(data), e)
		}
		// Startup is asynchronous. Observe the original process (never
		// replay start), retaining every page for the cwd/secret/prompt checks.
		var initial strings.Builder
		for deadline := time.Now().Add(20 * time.Second); ; {
			got := txt(good(a, "read_process_output", gen, map[string]any{"pid": pid, "timeout_ms": 1000}))
			initial.WriteString(got)
			if strings.Contains(initial.String(), "private-env-leaked") {
				t.Fatal(initial.String())
			}
			if strings.Contains(initial.String(), ">>> ") && strings.Contains(initial.String(), "edited-marker") {
				break
			}
			if time.Now().After(deadline) || strings.Contains(got, "Process has finished") || strings.Contains(got, "exit code ") {
				t.Fatalf("native process %d did not publish cwd and prompt: %s", pid, initial.String())
			}
		}
		for _, input := range []string{"turn-one", "turn-two"} {
			got := txt(good(a, "interact_with_process", gen, map[string]any{"pid": pid, "input": input, "timeout_ms": 3000}))
			if !strings.Contains(got, "reply:"+input) || strings.Contains(got, "timeout reached") {
				t.Fatal(got)
			}
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			got := txt(good(a, "read_process_output", gen, map[string]any{"pid": pid, "offset": -20}))
			if strings.Contains(got, "exit code 7") {
				if !strings.Contains(got, "reply:turn-one") || !strings.Contains(got, "reply:turn-two") {
					t.Fatal(got)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("completed output unavailable", got)
			}
			time.Sleep(20 * time.Millisecond)
		}
		other := startProcess(sleeper, 100)
		if got := txt(good(a, "force_terminate", gen, map[string]any{"pid": other})); !strings.Contains(got, "Successfully initiated termination") {
			t.Fatal(got)
		}
		if got := txt(good(a, "list_sessions", "", map[string]any{})); strings.Contains(got, fmt.Sprintf("PID: %d,", other)) {
			t.Fatal(got)
		}
		// A real pending native read emits an SDK progress notification,
		// then cancellation terminates only that request, not the process.
		pending := startProcess(sleeper, 100)
		readAsync := func(c context.Context, consumer *mcp.ClientSession, pid int) chan error {
			done := make(chan error, 1)
			params := &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": "native", "name": "read_process_output", "provider_generation": gen, "arguments": map[string]any{"pid": pid, "timeout_ms": 20000}}}
			params.SetProgressToken("native-read")
			go func() {
				r, e := consumer.CallTool(c, params)
				if e == nil && r != nil && r.IsError {
					e = errors.New("tool returned error")
				}
				done <- e
			}()
			return done
		}
		waitProgress := func() {
			t.Helper()
			select {
			case n := <-progressA:
				if n.ProgressToken != "native-read" || n.Message != "Reading process output" {
					t.Fatal(n)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("native progress missing")
			}
			select {
			case n := <-progressB:
				t.Fatal("progress crossed consumers", n)
			default:
			}
		}
		waitError := func(done chan error) {
			t.Helper()
			select {
			case e := <-done:
				if e == nil {
					t.Fatal("pending read unexpectedly completed")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("native request not canceled")
			}
		}
		readCtx, stopRead := context.WithCancel(ctx)
		defer stopRead()
		waiting := readAsync(readCtx, a, pending)
		waitProgress()
		stopRead()
		waitError(waiting)
		if got := txt(good(b, "read_file", "", map[string]any{"path": path})); !strings.Contains(got, "edited-marker") {
			t.Fatal(got)
		}
		// Reconnect without replacing Provider or replaying a call.
		waiting = readAsync(ctx, a, pending)
		waitProgress()
		session.Close()
		waitError(waiting)
		for deadline := time.Now().Add(10 * time.Second); ; {
			next, ok := srv.Lookup(pin)
			if ok && next != session {
				session = next
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("device did not reconnect")
			}
			time.Sleep(20 * time.Millisecond)
		}
		if catalog(a) != gen {
			t.Fatal("transport reconnect replaced provider")
		}
		if got := txt(good(a, "list_sessions", "", map[string]any{})); !strings.Contains(got, fmt.Sprintf("PID: %d,", pending)) {
			t.Fatal("cancel/disconnect terminated process", got)
		}
		good(a, "force_terminate", gen, map[string]any{"pid": pending})
		// Another process remains active when Device generation closes.
		startProcess(sleeper, 100)
	}
	stop()
	stop = nil
	entries, e := os.ReadDir(state)
	if e != nil || len(entries) != 1 || entries[0].Name() != "search-cache" || !entries[0].IsDir() {
		t.Fatal("private generation state not released", entries, e)
	}
	// The shared cache container and global lock intentionally survive; all
	// generation leases, extracted executables and search rows must be gone.
	entries, e = os.ReadDir(filepath.Join(state, "search-cache"))
	if e != nil || len(entries) != 1 || entries[0].Name() != ".lock" || entries[0].IsDir() {
		t.Fatal("native search generation not released", entries, e)
	}
	_, stop = start()
	if next := catalog(a); next == gen {
		t.Fatal("generation reused")
	}
	denied(a, "get_more_search_results", gen, page)
	if host {
		denied(a, "read_process_output", gen, map[string]any{"pid": pid})
	}
	t.Logf("real candidate Device: %d frozen tool schemas, file/edit/search, explicit cwd, grant denial, consumer ownership, fresh generation; host terminal=%t", len(names), host)
}
