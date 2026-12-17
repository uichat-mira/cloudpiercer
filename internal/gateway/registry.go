package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

// DeviceBinding maps a stable operator-assigned ID to a verified leaf credential.
// Operator-approved transport credentials are separate from account identity.
type DeviceBinding struct {
	ID        string
	Principal transport.Principal
	Owner     string
}
type ConsumerGrant struct {
	TokenHash [32]byte
	Devices   []string
}

// DeviceDetails contains display metadata only. The ID remains the routing key.
type DeviceDetails struct {
	Name string `json:"name"`
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

type Registry struct {
	// Set before serving. False means the approved binding has since changed.
	DeviceDetails func(string, transport.Principal) (DeviceDetails, bool)

	pinMu        sync.RWMutex
	pinHistory   map[transport.Principal]string
	devices      map[string]transport.Principal
	grants       []ConsumerGrant
	pins         map[transport.Principal]bool
	accountOwned bool
	owners       map[string]string
}

var validID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$")

func newDeviceRegistry(bindings []DeviceBinding) (*Registry, error) {
	r := &Registry{devices: make(map[string]transport.Principal), pins: make(map[transport.Principal]bool), pinHistory: make(map[transport.Principal]string)}
	if len(bindings) == 0 {
		return nil, errors.New("device bindings required")
	}
	for _, b := range bindings {
		if !validID.MatchString(b.ID) {
			return nil, errors.New("invalid device binding")
		}
		if _, ok := r.devices[b.ID]; ok || r.pins[b.Principal] {
			return nil, errors.New("duplicate device ID or credential")
		}
		r.devices[b.ID] = b.Principal
		if b.Principal != (transport.Principal{}) {
			r.pins[b.Principal] = true
			r.pinHistory[b.Principal] = b.ID
		}
	}
	return r, nil
}

// AccountOwned reports whether the durable account-owned ledger, rather than
// configured device slots, is the sole authority for controlled resources.
func (r *Registry) AccountOwned() bool { return r.accountOwned }

func newOwnedDeviceRegistry() *Registry {
	return &Registry{accountOwned: true, devices: map[string]transport.Principal{}, pins: map[transport.Principal]bool{}, pinHistory: map[transport.Principal]string{}, owners: map[string]string{}}
}

func validAccount(s string) bool {
	return s != "" && len(s) <= 128 && strings.TrimSpace(s) == s
}

func (r *Registry) ownedDevices(account string) []string {
	r.pinMu.RLock()
	defer r.pinMu.RUnlock()
	ids := []string{}
	for id, owner := range r.owners {
		if owner == account && r.devices[id] != (transport.Principal{}) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (r *Registry) ownedPin(account, id string) (transport.Principal, bool) {
	r.pinMu.RLock()
	defer r.pinMu.RUnlock()
	p := r.devices[id]
	return p, validAccount(account) && r.owners[id] == account && p != (transport.Principal{})
}

// delegatedPins validates every explicitly selected device and captures its
// credential generation under one ledger lock. Device ownership and pin retirement remain
// the authority at invocation time; this snapshot can only restrict access.
func (r *Registry) delegatedPins(account string, ids []string) (map[string]transport.Principal, bool) {
	r.pinMu.RLock()
	defer r.pinMu.RUnlock()
	if !r.accountOwned || !validAccount(account) || len(ids) == 0 {
		return nil, false
	}
	pins := make(map[string]transport.Principal, len(ids))
	for _, id := range ids {
		p := r.devices[id]
		if r.owners[id] != account || p == (transport.Principal{}) {
			return nil, false
		}
		if _, exists := pins[id]; exists {
			return nil, false
		}
		pins[id] = p
	}
	return pins, true
}

func NewRegistry(bindings []DeviceBinding, grants []ConsumerGrant) (*Registry, error) {
	if len(grants) == 0 {
		return nil, errors.New("consumer grants required")
	}
	r, err := newDeviceRegistry(bindings)
	if err != nil {
		return nil, err
	}
	tokens := make(map[[32]byte]bool)
	for _, g := range grants {
		if g.TokenHash == ([32]byte{}) || tokens[g.TokenHash] || len(g.Devices) == 0 {
			return nil, errors.New("invalid or duplicate consumer grant")
		}
		tokens[g.TokenHash] = true
		devices, err := r.grantedDevices(g.Devices)
		if err != nil {
			return nil, err
		}
		copyGrant := ConsumerGrant{TokenHash: g.TokenHash, Devices: devices}
		r.grants = append(r.grants, copyGrant)
	}
	return r, nil
}

func (r *Registry) grantedDevices(ids []string) ([]string, error) {
	r.pinMu.RLock()
	defer r.pinMu.RUnlock()
	if len(ids) == 0 {
		return nil, errors.New("empty device grant")
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := r.devices[id]; !ok || seen[id] {
			return nil, errors.New("unknown or duplicate device in grant")
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

// TransportTLS retains normal mTLS validation, additionally admitting only
// registered device credentials. The original config can still serve WAN MCP
// consumers whose certificates are not device identities.
func (r *Registry) TransportTLS(base *tls.Config) *tls.Config {
	c := base.Clone()
	previous := c.VerifyConnection
	c.VerifyConnection = func(state tls.ConnectionState) error {
		if previous != nil {
			if err := previous(state); err != nil {
				return err
			}
		}
		if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 || !r.admitted(sha256.Sum256(state.PeerCertificates[0].Raw)) {
			return errors.New("unregistered device credential")
		}
		return nil
	}
	return c
}

type lookupFunc func(transport.Principal) (*transport.Session, bool)
type catalogCache struct {
	mu      sync.Mutex
	session *transport.Session
	handler http.Handler
}
type routedConsumer struct {
	grant   ConsumerGrant
	handler http.Handler
}

// Handler creates a stable SDK MCP surface for each consumer. Multi-device
// requests must carry an explicit device ID, never a mutable global selection.
// Legacy single-device pilot keeps its original direct schema for the deployed
// smoke/client; its snapshot is pinned to the exact transport session.
func (r *Registry) Handler(lookup lookupFunc, proxy, legacy bool) http.Handler {
	consumers := make([]routedConsumer, 0, len(r.grants))
	wrap := func(s *mcp.Server) http.Handler {
		return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: legacy, DisableLocalhostProtection: proxy, PropagateRequestCancellation: true})
	}
	for _, g := range r.grants {
		c := routedConsumer{grant: g}
		if legacy && len(g.Devices) == 1 {
			pin := r.pin(g.Devices[0])
			cache := &catalogCache{}
			c.handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				s, ok := lookup(pin)
				if !ok {
					http.Error(w, "device offline", http.StatusServiceUnavailable)
					return
				}
				cache.mu.Lock()
				if cache.session != s || cache.handler == nil {
					ctx, cancel := context.WithTimeout(req.Context(), 5*time.Second)
					gs, err := New(ctx, s.Open)
					cancel()
					if err != nil {
						cache.mu.Unlock()
						http.Error(w, "device catalog unavailable", http.StatusServiceUnavailable)
						return
					}
					cache.session, cache.handler = s, wrap(gs)
				}
				handler := cache.handler
				cache.mu.Unlock()
				handler.ServeHTTP(w, req)
			})
		} else {
			c.handler = wrap(r.multiServer(g, lookup, rand.Text()))
		}
		consumers = append(consumers, c)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		values := req.Header.Values("Authorization")
		if len(values) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", 401)
			return
		}
		hash := sha256.Sum256([]byte(values[0]))
		match := -1
		for i, c := range consumers {
			if subtle.ConstantTimeCompare(hash[:], c.grant.TokenHash[:]) == 1 {
				match = i
			}
		}
		if match < 0 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", 401)
			return
		}
		if req.Method == "POST" {
			req.Body = http.MaxBytesReader(w, req.Body, transport.MaxRequestFrameSize)
		}
		consumers[match].handler.ServeHTTP(w, req)
	})
}
func objectSchema(properties map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}
func jsonResult(v any) (*mcp.CallToolResult, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
}

// The low-level SDK handler does not validate its input schema. Reject
// missing, unknown and duplicated routing keys instead of letting JSON's
// last-key-wins decoding silently select a different target.
func decodeRouteArgs(raw json.RawMessage, keys ...string) (map[string]json.RawMessage, error) {
	return decodeRouteFields(raw, keys, nil)
}
func decodeRouteFields(raw json.RawMessage, keys, optional []string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return nil, errors.New("object arguments required")
	}
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		allowed[k] = true
	}
	for _, k := range optional {
		allowed[k] = true
	}
	fields := make(map[string]json.RawMessage, len(keys))
	for d.More() {
		k, err := d.Token()
		name, ok := k.(string)
		if err != nil || !ok || !allowed[name] || fields[name] != nil {
			return nil, errors.New("unknown or duplicate routing argument")
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		fields[name] = v
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return nil, errors.New("invalid arguments object")
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("unexpected trailing arguments")
	}
	for _, k := range keys {
		if fields[k] == nil {
			return nil, errors.New("missing required routing argument")
		}
	}
	return fields, nil
}
func (r *Registry) multiServer(g ConsumerGrant, lookup lookupFunc, owner string) *mcp.Server {
	permitted := make(map[string]bool, len(g.Devices))
	for _, id := range g.Devices {
		permitted[id] = true
	}
	return r.routedServer(lookup, func(context.Context) []string { return g.Devices }, func(_ context.Context, id string) (transport.Principal, bool) {
		p := r.pin(id)
		return p, permitted[id] && p != (transport.Principal{})
	}, func(context.Context) string { return owner })
}

// Resolve authorization and the current pin at invocation time, including on
// an already established consumer connection. Never cache a device grant.
func (r *Registry) routedServer(lookup lookupFunc, devices func(context.Context) []string, pin func(context.Context, string) (transport.Principal, bool), owner func(context.Context) string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "cloudpiercer", Version: "0.0.1"}, nil)
	target := func(ctx context.Context, id string) (*transport.Session, error) {
		if id == "" {
			return nil, errors.New("explicit device_id required")
		}
		p, allowed := pin(ctx, id)
		if !allowed {
			return nil, errors.New("authorization: device not authorized")
		}
		session, ok := lookup(p)
		if !ok {
			return nil, transport.ErrOffline
		}
		return session, nil
	}
	// Capability evidence is scoped to the exact live transport session.
	// A pre-009 managed device must not silently bypass ownership checks.
	type providerCapability struct {
		session *transport.Session
		scoped  bool
		managed bool
	}
	var capabilityMu sync.Mutex
	capabilities := make(map[string]providerCapability)
	remember := func(id string, session *transport.Session, res response) providerCapability {
		cap := providerCapability{session: session, scoped: res.ScopedHandles, managed: res.Generation != ""}
		capabilityMu.Lock()
		capabilities[id] = cap
		capabilityMu.Unlock()
		return cap
	}
	verify := func(ctx context.Context, id string, session *transport.Session, name string) error {
		capabilityMu.Lock()
		cap := capabilities[id]
		capabilityMu.Unlock()
		if cap.session != session {
			res, err := exchange(ctx, session.Open, request{Method: "list"})
			if err != nil {
				return err
			}
			cap = remember(id, session, res)
		}
		if cap.managed && !cap.scoped || handleResult(name) && !cap.scoped {
			return errors.New("device does not support consumer-scoped handles; update the managed device")
		}
		return nil
	}
	type deviceStatus struct {
		DeviceDetails
		ID     string `json:"device_id"`
		Online bool   `json:"online"`
	}
	stringSchema := map[string]any{"type": "string", "minLength": 1}
	// Describe the outer MCP operations, not the tools nested in their results.
	// Arbitrary granted DC calls cannot inherit a read-only hint.
	no, yes := false, true
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &no, IdempotentHint: true, OpenWorldHint: &no}
	execution := &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &yes, IdempotentHint: false, OpenWorldHint: &yes}
	s.AddTool(&mcp.Tool{Name: "list_devices", Annotations: readOnly, Description: "List authorized devices with device_id, name, os, arch and online status. Names may repeat or change. Use device_id for calls. Unknown os and arch are empty strings.", InputSchema: objectSchema(map[string]any{})}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ids := devices(ctx)
		list := make([]deviceStatus, 0, len(ids))
		for _, id := range ids {
			p, allowed := pin(ctx, id)
			if !allowed {
				continue
			}
			details := DeviceDetails{Name: deviceinfo.FallbackName(id)}
			if r.DeviceDetails != nil {
				var current bool
				details, current = r.DeviceDetails(id, p)
				if !current {
					continue
				}
			}
			_, online := lookup(p)
			list = append(list, deviceStatus{ID: id, Online: online, DeviceDetails: details})
		}
		return jsonResult(list)
	})
	s.AddTool(&mcp.Tool{Name: "list_device_tools", Annotations: readOnly, Description: "Discover the actual granted DC tool schemas on an explicit device.", InputSchema: objectSchema(map[string]any{"device_id": stringSchema}, "device_id")}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		fields, err := decodeRouteArgs(req.Params.Arguments, "device_id")
		if err != nil {
			return nil, err
		}
		var id string
		if err := json.Unmarshal(fields["device_id"], &id); err != nil {
			return nil, err
		}
		session, err := target(ctx, id)
		if err != nil {
			return nil, err
		}
		res, err := exchange(ctx, session.Open, request{Method: "list"})
		if err != nil {
			return nil, err
		}
		cap := remember(id, session, res)
		if cap.managed && !cap.scoped {
			return nil, errors.New("managed device requires consumer-isolation update")
		}
		result, err := jsonResult(res.Tools)
		if err == nil && res.Generation != "" {
			result.Meta = mcp.Meta{"cloudpiercer/provider_generation": res.Generation}
		}
		return result, err
	})
	s.AddTool(&mcp.Tool{Name: "call_device_tool", Annotations: execution, Description: "Call a granted Desktop Commander tool on an explicit device. Use list_device_tools for its original schema. Each credential owns its own DC handles. For terminal/search handle operations, pass the provider_generation returned with that handle; never reuse old handles after restart.", InputSchema: objectSchema(map[string]any{"device_id": stringSchema, "name": stringSchema, "arguments": map[string]any{"type": "object"}, "provider_generation": stringSchema}, "device_id", "name", "arguments")}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		fields, err := decodeRouteFields(req.Params.Arguments, []string{"device_id", "name", "arguments"}, []string{"provider_generation"})
		if err != nil {
			return nil, err
		}
		var id, name string
		if err := json.Unmarshal(fields["device_id"], &id); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(fields["name"], &name); err != nil {
			return nil, err
		}
		var generation string
		if raw, ok := fields["provider_generation"]; ok {
			if err := json.Unmarshal(raw, &generation); err != nil || generation == "" {
				return nil, errors.New("invalid provider_generation")
			}
		}
		arguments := bytes.TrimSpace(fields["arguments"])
		if name == "" || len(arguments) == 0 || arguments[0] != '{' {
			return nil, errors.New("tool name and object arguments required")
		}
		session, err := target(ctx, id)
		if err != nil {
			return nil, err
		}
		if err := verify(ctx, id, session, name); err != nil {
			return nil, err
		}
		token := req.Params.GetProgressToken()
		res, err := exchangeProgress(ctx, session.Open, request{Method: "call", Name: name, Arguments: arguments, Generation: generation, Owner: owner(ctx), WantProgress: token != nil}, func(n *mcp.ProgressNotificationParams) {
			if token == nil {
				return
			}
			n.ProgressToken = token
			_ = req.Session.NotifyProgress(ctx, n)
		})
		if err != nil {
			return nil, err
		}
		if res.Result == nil {
			return nil, errors.New("device response: missing provider result")
		}
		return res.Result, nil
	})
	return s
}

func (r *Registry) pin(id string) transport.Principal {
	r.pinMu.RLock()
	defer r.pinMu.RUnlock()
	return r.devices[id]
}
func (r *Registry) admitted(p transport.Principal) bool {
	r.pinMu.RLock()
	defer r.pinMu.RUnlock()
	return r.pins[p]
}

// ReplacePinSnapshot restores and advances the authoritative credential
// ledger. Retired fingerprints must remain recorded, even across restart.
func (r *Registry) ReplacePinSnapshot(bindings, retired []DeviceBinding) ([]transport.Principal, error) {
	return r.replacePins(bindings, retired, nil)
}

// CommitPinSnapshot validates the same ledger, persists it, then publishes it
// under the registry lock. A failed persistence must not change admission.
func (r *Registry) CommitPinSnapshot(bindings, retired []DeviceBinding, persist func() error) ([]transport.Principal, error) {
	if persist == nil {
		return nil, errors.New("persistence required")
	}
	return r.replacePins(bindings, retired, persist)
}

func (r *Registry) IsConsumerToken(token string) bool {
	hash := sha256.Sum256([]byte("Bearer " + token))
	for _, grant := range r.grants {
		if subtle.ConstantTimeCompare(hash[:], grant.TokenHash[:]) == 1 {
			return true
		}
	}
	return false
}

func (r *Registry) replacePins(bindings, history []DeviceBinding, persist func() error) ([]transport.Principal, error) {
	r.pinMu.Lock()
	defer r.pinMu.Unlock()
	if !r.accountOwned && len(bindings) != len(r.devices) {
		return nil, errors.New("pin snapshot must contain every configured device ID")
	}
	nextOwners := make(map[string]string, len(bindings))
	next := make(map[string]transport.Principal, len(bindings))
	pins := make(map[transport.Principal]bool, len(bindings))
	for _, b := range bindings {
		if r.accountOwned {
			if !validID.MatchString(b.ID) || !validAccount(b.Owner) {
				return nil, errors.New("device ID and verified owner required")
			}
			if old, ok := r.owners[b.ID]; ok && old != b.Owner {
				return nil, errors.New("device owner cannot change")
			}
			nextOwners[b.ID] = b.Owner
		} else if _, ok := r.devices[b.ID]; !ok {
			return nil, errors.New("unknown device ID")
		}
		if _, ok := next[b.ID]; ok {
			return nil, errors.New("duplicate device ID")
		}
		if b.Principal != (transport.Principal{}) {
			if pins[b.Principal] {
				return nil, errors.New("duplicate device credential")
			}
			if old, ok := r.pinHistory[b.Principal]; ok && old != b.ID {
				return nil, errors.New("credential cannot move between devices")
			}
			// Never silently re-enable a credential withdrawn earlier in this process.
			if old, ok := r.pinHistory[b.Principal]; ok && old == b.ID && r.devices[b.ID] != b.Principal {
				return nil, errors.New("retired credential cannot be re-enabled")
			}
			pins[b.Principal] = true
		}
		next[b.ID] = b.Principal
	}
	if r.accountOwned {
		for id := range r.devices {
			if _, ok := next[id]; !ok {
				return nil, errors.New("snapshot omitted owned device")
			}
		}
	}
	// Validate the complete durable ledger before mutating any registry state.
	// A retired fingerprint can never appear among the active bindings.
	ledger := make(map[transport.Principal]string, len(history))
	for _, b := range history {
		if _, ok := next[b.ID]; !ok || b.Principal == (transport.Principal{}) || pins[b.Principal] {
			return nil, errors.New("invalid retired device credential")
		}
		if _, ok := ledger[b.Principal]; ok {
			return nil, errors.New("duplicate retired device credential")
		}
		if old, ok := r.pinHistory[b.Principal]; ok && old != b.ID {
			return nil, errors.New("retired credential cannot move between devices")
		}
		ledger[b.Principal] = b.ID
	}
	for p, id := range r.pinHistory {
		if !pins[p] && ledger[p] != id {
			return nil, errors.New("snapshot omitted retired credential")
		}
	}
	if persist != nil {
		if err := persist(); err != nil {
			return nil, err
		}
	}
	var retired []transport.Principal
	for p := range r.pins {
		if !pins[p] {
			retired = append(retired, p)
		}
	}
	for id, p := range next {
		if p != (transport.Principal{}) {
			r.pinHistory[p] = id
		}
	}
	for p, id := range ledger {
		r.pinHistory[p] = id
	}
	r.devices = next
	r.pins = pins
	if r.accountOwned {
		r.owners = nextOwners
	}
	return retired, nil
}
