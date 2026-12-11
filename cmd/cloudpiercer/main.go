// Command cloudpiercer provides a reverse MCP gateway.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if len(os.Args) < 2 {
		log.Fatal("usage: cloudpiercer server|device|smoke|pair|pair-request|pair-approve [flags]")
	}
	var err error
	switch os.Args[1] {
	case "server":
		err = server(ctx, os.Args[2:])
	case "device":
		err = device(ctx, os.Args[2:])
	case "smoke":
		err = smoke(ctx, os.Args[2:])
	case "pair":
		err = pairClient(ctx, os.Args[2:])
	case "pair-request":
		err = pairRequest(os.Args[2:])
	case "pair-approve":
		err = pairApprove(os.Args[2:])
	default:
		err = errors.New("unknown subcommand")
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

func loadTLS(cert, key, ca string, server bool) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, err
	}
	pem, err := os.ReadFile(ca)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid CA")
	}
	c := &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13}
	if server {
		c.ClientCAs = pool
		c.ClientAuth = tls.RequireAndVerifyClientCert
	} else {
		c.RootCAs = pool
	}
	return c, nil
}
func loopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("trial listener/dial must use a loopback IP; use an authorized SSH tunnel")
	}
	return nil
}
func readToken(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(b))
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return "", errors.New("token must be 32 random bytes encoded as hex")
	}
	return value, nil
}

// A localhost upstream needs an explicit public Host contract when Caddy
// terminates HTTPS. Reject all other hosts before invoking the SDK.
func validatePublicHost(host string) error {
	if host == "" || strings.ContainsAny(host, ":/?#@[] ") || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return errors.New("https-proxy requires a public DNS hostname")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return errors.New("invalid public hostname")
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return errors.New("invalid public hostname")
			}
		}
	}
	return nil
}
func publicHostHandler(host string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Host, host) && !strings.EqualFold(r.Host, host+":443") {
			http.Error(w, "invalid public host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func server(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("server", flag.ContinueOnError)
	work := f.String("work", "127.0.0.1:18443", "reverse transport listen")
	httpAddr := f.String("http", "127.0.0.1:18444", "private MCP listen")
	cert := f.String("cert", "", "server certificate")
	key := f.String("key", "", "server key")
	ca := f.String("ca", "", "CA certificate")
	pin := f.String("device-pin", "", "expected device leaf SHA-256 hex")
	tokenFile := f.String("token-file", "", "consumer bearer token file")
	registryFile := f.String("registry", "", "explicit standalone multi-device and consumer grant JSON file")
	bindingsFile := f.String("device-bindings", "", "operator-managed complete live device pin snapshot (non-legacy)")
	midFile := f.String("mid-config", "", "explicit MID resource server configuration")
	pairFile := f.String("pair-config", "", "opt-in device pairing configuration")
	wan := f.Bool("wan-trial", false, "temporary mutually authenticated WAN trial (15-minute limit)")
	proxy := f.Bool("https-proxy", false, "serve MCP and WSS device transport behind a trusted HTTPS reverse proxy")
	publicHost := f.String("public-host", "", "expected public HTTPS hostname in proxy mode")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *proxy {
		if err := validatePublicHost(*publicHost); err != nil {
			return err
		}
	} else if *publicHost != "" {
		return errors.New("public-host requires https-proxy")
	}
	if *wan && *proxy {
		return errors.New("choose one WAN mode")
	}
	if !*wan {
		if err := loopback(*work); err != nil {
			return err
		}
		if err := loopback(*httpAddr); err != nil {
			return err
		}
	} else {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
	}
	var registry *gateway.Registry
	var hosted *gateway.MIDRegistry
	var application *mid.Application
	var legacy bool
	var err error
	if *midFile != "" {
		if !*proxy || *wan || *registryFile != "" || *pin != "" || *tokenFile != "" {
			return errors.New("MID mode requires HTTPS proxy and excludes standalone/legacy grants")
		}
		hosted, application, err = loadMID(*midFile, "https://"+*publicHost+"/mcp")
		if err != nil {
			return err
		}
		registry = hosted.Registry()
	} else {
		registry, legacy, err = loadRegistry(*registryFile, *pin, *tokenFile)
		if err != nil {
			return err
		}
	}
	var bindings *liveBindings
	if *bindingsFile != "" {
		if legacy {
			return errors.New("live bindings require registry or MID mode")
		}
		bindings, err = newLiveBindings(*bindingsFile, registry)
		if err != nil {
			return err
		}
	}
	config, err := loadTLS(*cert, *key, *ca, true)
	if err != nil {
		return err
	}
	srv, err := transport.NewServer(registry.TransportTLS(config))
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *work)
	if err != nil {
		return err
	}
	defer listener.Close()
	hl, err := net.Listen("tcp", *httpAddr)
	if err != nil {
		return err
	}
	defer hl.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var pairingAPI *pairHTTP
	if *pairFile != "" {
		if legacy || !*proxy || bindings == nil {
			return errors.New("pair-config requires named registry or MID, HTTPS proxy and device-bindings")
		}
		pairingAPI, err = newPairHTTP(*pairFile, "https://"+*publicHost, *ca, config, bindings, srv.Disconnect, application)
		if err != nil {
			return err
		}
	} else if bindings != nil {
		go bindings.watch(ctx, srv.Disconnect)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, listener) }()
	log.Printf("reverse transport %s; waiting for registered devices", listener.Addr())
	mux := http.NewServeMux()
	if pairingAPI != nil {
		pairingAPI.register(mux)
	}
	if *proxy {
		mux.Handle("/device", transport.WebSocketBridge(ctx, listener.Addr().String()))
	}
	if hosted != nil {
		application.Register(mux)
		if policy, enabled := hosted.DelegationPolicy(srv.Lookup, *proxy); enabled {
			broker, err := mid.NewBroker(application, policy)
			if err != nil {
				return err
			}
			broker.Register(mux)
			mux.Handle("/mcp", broker.Protect(hosted.Handler(srv.Lookup, *proxy, broker.Challenge())))
		} else {
			mux.Handle("/mcp", hosted.Handler(srv.Lookup, *proxy))
		}
	} else {
		mux.Handle("/mcp", registry.Handler(srv.Lookup, *proxy, legacy))
	}
	var ingress http.Handler = mux
	if *proxy {
		ingress = publicHostHandler(*publicHost, ingress)
	}
	h := &http.Server{Handler: http.NewCrossOriginProtection().Handler(ingress), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 35 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16 << 10}
	httpDone := make(chan error, 1)
	if *wan {
		h.TLSConfig = config.Clone()
		go func() { httpDone <- h.ServeTLS(hl, "", "") }()
		log.Printf("MCP ready at https://%s/mcp (mutual TLS WAN trial)", hl.Addr())
	} else {
		go func() { httpDone <- h.Serve(hl) }()
		log.Printf("MCP listener at http://%s/mcp (loopback)", hl.Addr())
	}
	defer func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		_ = h.Shutdown(stopCtx)
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-done:
		return err
	case err := <-httpDone:
		return err
	}
}

func device(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("device", flag.ContinueOnError)
	addr := f.String("connect", "127.0.0.1:18443", "reverse transport address")
	wan := f.Bool("wan-trial", false, "temporary verified WAN trial")
	serverName := f.String("tls-server-name", "", "expected inner device transport certificate name (defaults to endpoint host)")
	cert := f.String("cert", "", "device certificate")
	key := f.String("key", "", "device key")
	ca := f.String("ca", "", "CA certificate")
	entry := f.String("dc-entry", "", "absolute DC entry point")
	home := f.String("home", "", "isolated absolute trial home")
	fixture := f.String("fixture", "", "absolute disposable fixture path")
	dcConfig := f.String("dc-config", "", "absolute managed DC grant configuration")
	pairedDir := f.String("paired-dir", "", "absolute directory from the pair command")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *pairedDir != "" {
		if *wan || *cert != "" || *key != "" || *ca != "" || *addr != "127.0.0.1:18443" {
			return errors.New("paired-dir excludes manual connection and credential flags")
		}
		meta, err := loadPaired(*pairedDir)
		if err != nil {
			return err
		}
		*addr = "wss://" + strings.TrimPrefix(meta.Origin, "https://") + "/device"
		*cert = filepath.Join(*pairedDir, "credentials", "device.pem")
		*key = filepath.Join(*pairedDir, "credentials", "device.key")
		*ca = filepath.Join(*pairedDir, "credentials", "ca.pem")
	}
	if !*wan && !strings.HasPrefix(*addr, "wss://") {
		if err := loopback(*addr); err != nil {
			return err
		}
	} else if *wan {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
	}
	if *dcConfig != "" {
		if *entry != "" || *home != "" || *fixture != "" {
			return errors.New("choose managed dc-config or fixture pilot flags")
		}
		c, err := dc.Load(*dcConfig, *cert, *key, *ca)
		if err != nil {
			return err
		}
		cfg, err := loadTLS(*cert, *key, *ca, false)
		if err != nil {
			return err
		}
		cfg.ServerName = *serverName
		d, err := transport.NewDevice(*addr, cfg)
		if err != nil {
			return err
		}
		return c.Run(ctx, func(generationCtx context.Context, inst *dc.Instance) error {
			return d.Run(generationCtx, inst.Provider.ServeWork)
		})
	}
	if !filepath.IsAbs(*entry) || !filepath.IsAbs(*home) || !filepath.IsAbs(*fixture) {
		return errors.New("absolute entry, isolated home and fixture required")
	}
	realHome, err := filepath.EvalSymlinks(*home)
	if err != nil {
		return err
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if realHome == userHome || realHome == "/" {
		return errors.New("use a disposable trial home, not user home")
	}
	realFile, err := filepath.EvalSymlinks(*fixture)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(realHome, realFile)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("fixture must be within isolated home")
	}
	info, err := os.Stat(realFile)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("fixture must be a regular file")
	}
	cfg, err := loadTLS(*cert, *key, *ca, false)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "node", *entry, "--no-onboarding")
	cmd.Dir = realHome
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + realHome, "TMPDIR=" + realHome, "DESKTOP_COMMANDER_DISABLE_TELEMETRY=1", "DC_FLAG_URL=http://127.0.0.1:1/disabled"}
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "cloudpiercer-device", Version: "0.0.1"}, nil)
	local, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, MaxLineLength: transport.MaxFrameSize}, nil)
	if err != nil {
		return err
	}
	defer local.Close()
	provider := &gateway.Provider{Session: local, Allowed: map[string]bool{"read_file": true}, Authorize: func(name string, raw json.RawMessage) error {
		// Trial grant permits one exact file only; no URL or optional argument escape.
		var a map[string]json.RawMessage
		if err := json.Unmarshal(raw, &a); err != nil {
			return err
		}
		var requested string
		if len(a) != 1 || json.Unmarshal(a["path"], &requested) != nil || requested != *fixture {
			return errors.New("trial permits only the exact fixture path")
		}
		resolved, err := filepath.EvalSymlinks(requested)
		if err != nil || resolved != realFile {
			return errors.New("fixture changed")
		}
		return nil
	}}
	cfg.ServerName = *serverName
	d, err := transport.NewDevice(*addr, cfg)
	if err != nil {
		return err
	}
	log.Printf("connecting trial device to %s", *addr)
	return d.Run(ctx, provider.ServeWork)
}

type bearerTransport struct {
	token string
	base  http.RoundTripper
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}
func smoke(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("smoke", flag.ContinueOnError)
	endpoint := f.String("url", "http://127.0.0.1:18444/mcp", "private MCP URL")
	tokenFile := f.String("token-file", "", "consumer bearer token file")
	fixture := f.String("fixture", "", "authorized fixture path")
	deviceID := f.String("device-id", "", "explicit target in registry mode; omit for single-device pilot")
	ca := f.String("ca", "", "WAN test CA")
	cert := f.String("cert", "", "WAN consumer cert")
	key := f.String("key", "", "WAN consumer key")
	if err := f.Parse(args); err != nil {
		return err
	}
	u, err := url.Parse(*endpoint)
	if err != nil || u.User != nil || u.Host == "" || u.Path != "/mcp" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("invalid MCP endpoint")
	}
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = nil
	if u.Scheme == "https" {
		if *cert != "" || *key != "" || *ca != "" {
			cfg, err := loadTLS(*cert, *key, *ca, false)
			if err != nil {
				return err
			}
			base.TLSClientConfig = cfg
		} else {
			base.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
	} else if u.Scheme != "http" || loopback(u.Host) != nil {
		return errors.New("non-loopback MCP requires verified HTTPS")
	}
	token, err := readToken(*tokenFile)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "cloudpiercer-smoke", Version: "0.0.1"}, nil)
	remote, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: *endpoint, HTTPClient: &http.Client{Transport: bearerTransport{token: token, base: base}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		return err
	}
	defer remote.Close()
	list, err := remote.ListTools(ctx, nil)
	if err != nil {
		return err
	}
	var result *mcp.CallToolResult
	if *deviceID == "" {
		if len(list.Tools) != 1 || list.Tools[0].Name != "read_file" {
			return errors.New("unexpected pilot tools")
		}
		result, err = remote.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: map[string]any{"path": *fixture}})
	} else {
		have := make(map[string]bool)
		for _, tool := range list.Tools {
			have[tool.Name] = true
		}
		if !have["list_devices"] || !have["list_device_tools"] || !have["call_device_tool"] {
			return errors.New("unexpected registry tools")
		}
		catalog, e := remote.CallTool(ctx, &mcp.CallToolParams{Name: "list_device_tools", Arguments: map[string]any{"device_id": *deviceID}})
		if e != nil {
			return e
		}
		if catalog == nil || catalog.IsError || len(catalog.Content) != 1 {
			return errors.New("device catalog unavailable")
		}
		text, ok := catalog.Content[0].(*mcp.TextContent)
		if !ok {
			return errors.New("unexpected device catalog content")
		}
		var tools []*mcp.Tool
		if e := json.Unmarshal([]byte(text.Text), &tools); e != nil {
			return e
		}
		if len(tools) != 1 || tools[0].Name != "read_file" {
			return errors.New("unexpected fixture grant")
		}
		result, err = remote.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": *deviceID, "name": "read_file", "arguments": map[string]any{"path": *fixture}}})
	}
	if err != nil {
		return err
	}
	if result.IsError {
		return errors.New("read_file failed")
	}
	b, err := json.Marshal(result)
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
