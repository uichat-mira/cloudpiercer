package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/owner"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
	"github.com/uichat-mira/cloudpiercer/internal/webui"
)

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
	identity := f.String("identity", "", "local for private instance accounts in owner-dir")
	midFile := f.String("mid-config", "", "explicit MID resource server configuration")
	ownerDir := f.String("owner-dir", "", "private instance Owner state directory (HTTPS proxy)")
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
	if *ownerDir != "" && !*proxy {
		return errors.New("Owner requires HTTPS proxy")
	}
	var registry *gateway.Registry
	var hosted *gateway.MIDRegistry
	var application *mid.Application
	var legacy bool
	var err error
	if *identity != "" {
		if *identity != "local" || !*proxy || *wan || *ownerDir == "" || *midFile != "" || *registryFile != "" || *pin != "" || *tokenFile != "" || *pairFile == "" || *bindingsFile == "" {
			return errors.New("local accounts require HTTPS proxy, owner-dir, pairing and device bindings, excluding other identity modes")
		}
		application, err = mid.NewLocalApplication("https://"+*publicHost, *ownerDir)
		if err != nil {
			return err
		}
		hosted = gateway.NewLocalRegistry()
		registry = hosted.Registry()
	} else if *midFile != "" {
		if !*proxy || *wan || *registryFile != "" || *pin != "" || *tokenFile != "" {
			return errors.New("MID mode requires HTTPS proxy and excludes standalone/legacy grants")
		}
		hosted, application, err = loadMID(*midFile, "https://"+*publicHost+"/mcp", *ownerDir != "")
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
	if registry.AccountOwned() && (*pairFile == "" || *bindingsFile == "") {
		return errors.New("account-owned mode requires a managed durable binding ledger and pairing")
	}
	var instanceOwner *owner.Controller
	if *ownerDir != "" {
		instanceOwner, err = owner.New(*ownerDir, "https://"+*publicHost, application)
		if err != nil {
			return err
		}
		if application != nil {
			application.EnableOwnerUI()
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
		srv.OnDeviceInfo = func(p transport.Principal, i deviceinfo.Info) {
			if err := bindings.report(p, i); err != nil {
				log.Printf("device metadata: %v", err)
			}
		}
	} else if bindings != nil {
		go bindings.watch(ctx, srv.Disconnect)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, listener) }()
	log.Printf("reverse transport %s; waiting for registered devices", listener.Addr())
	mux := http.NewServeMux()
	if instanceOwner != nil {
		instanceOwner.Register(mux)
	}
	if pairingAPI != nil {
		pairingAPI.online = func(pin transport.Principal) bool { _, ok := srv.Lookup(pin); return ok }
		pairingAPI.ownerUI = instanceOwner != nil
		pairingAPI.register(mux)
		if application != nil {
			application.EnableManagementUI(pairingAPI.managementAccount)
		} else {
			webui.Register(mux, webui.Page{Managed: true, OwnerEnabled: instanceOwner != nil}, nil)
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					http.NotFound(w, r)
					return
				}
				if r.Method != http.MethodGet {
					http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
					return
				}
				webui.Render(w, http.StatusOK, webui.Page{View: "home", Title: "穿云", Managed: true, OwnerEnabled: instanceOwner != nil, Endpoint: "https://" + *publicHost + "/mcp"})
			})
		}
	}
	if instanceOwner != nil && application == nil && pairingAPI == nil {
		webui.Register(mux, webui.Page{OwnerEnabled: true}, nil)
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", 405)
				return
			}
			webui.Render(w, 200, webui.Page{View: "home", Title: "穿云", OwnerEnabled: true, Endpoint: "https://" + *publicHost + "/mcp"})
		})
	}
	if *proxy {
		mux.Handle("/device", transport.WebSocketBridge(ctx, listener.Addr().String()))
	}
	if hosted != nil {
		application.Register(mux)
		if policy, enabled := hosted.DelegationPolicy(srv.Lookup, *proxy); enabled {
			var broker *mid.Broker
			var err error
			if registry.AccountOwned() {
				broker, err = mid.NewPersistentBroker(application, policy, filepath.Join(filepath.Dir(*bindingsFile), "oauth-clients.json"))
			} else {
				broker, err = mid.NewBroker(application, policy)
			}
			if err != nil {
				return err
			}
			if pairingAPI != nil && registry.AccountOwned() {
				pairingAPI.broker = broker
				broker.DevicesForDisplay = func(subject string) []webui.Device {
					var devices []webui.Device
					for _, slot := range bindings.ownedSlots(subject) {
						devices = append(devices, slot.view())
					}
					return devices
				}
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
	h := &http.Server{Handler: http.NewCrossOriginProtection().Handler(ingress), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 35 * time.Second, WriteTimeout: gateway.MaxRequestDuration + 10*time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16 << 10}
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
