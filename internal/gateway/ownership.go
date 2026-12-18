package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sync/semaphore"
)

// Ownership is scoped to a single provider lifetime, and never derived from
// caller-supplied identities. Retain PID tombstones for the lifetime to avoid
// transferring a recycled upstream PID to an earlier owner. Search IDs are
// monotonic in the pinned provider and can be reclaimed on confirmed absence.
type ownership struct {
	mu               sync.Mutex
	entries          map[string]string
	reserved         map[string]int
	processGate      *semaphore.Weighted
	searchGate       *semaphore.Weighted
	processUncertain bool
}

const maxHandles = 4096

func handlePrefix(name string) string {
	if name == "start_search" || name == "list_searches" {
		return "search:"
	}
	return "pid:"
}

var processHandle = regexp.MustCompile(`(?m)^(?:Process|Node\.js session) started with PID (-?[0-9]+)(?:[ (\n]|$)`)

const searchIDPattern = `search_(?:[0-9]+_[0-9]+|[A-Z2-7]{26})`

var searchHandle = regexp.MustCompile(`(?m)^Started (?:content|file) search session: (` + searchIDPattern + `)\s*$`)

func creation(name string) bool { return name == "start_process" || name == "start_search" }
func handleKey(name string, raw json.RawMessage) (string, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return "", errors.New("invalid handle arguments")
	}
	switch name {
	case "read_process_output", "interact_with_process", "force_terminate":
		var pid int64
		if json.Unmarshal(fields["pid"], &pid) != nil || pid == 0 {
			return "", errors.New("invalid process handle")
		}
		return "pid:" + strconv.FormatInt(pid, 10), nil
	case "get_more_search_results", "stop_search":
		var id string
		if json.Unmarshal(fields["sessionId"], &id) != nil || id == "" {
			return "", errors.New("invalid search handle")
		}
		return "search:" + id, nil
	}
	return "", errors.New("unknown handle operation")
}
func createdKey(name string, r *mcp.CallToolResult) (string, error) {
	// DC 0.3.5 intentionally removes internal structured facts. Only parse
	// the first text item's anchored public header, never subprocess output.
	if len(r.Content) == 0 {
		return "", errors.New("missing DC handle")
	}
	t, ok := r.Content[0].(*mcp.TextContent)
	if !ok {
		return "", errors.New("missing DC handle header")
	}
	line, _, _ := strings.Cut(t.Text, "\n")
	pattern, prefix := processHandle, "pid:"
	if name == "start_search" {
		pattern, prefix = searchHandle, "search:"
	}
	match := pattern.FindStringSubmatch(line)
	if len(match) != 2 {
		return "", errors.New("unrecognized DC handle header; operation may have started")
	}
	return prefix + match[1], nil
}
func (o *ownership) reserve(prefix string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	count := o.reserved[prefix]
	for k := range o.entries {
		if strings.HasPrefix(k, prefix) {
			count++
		}
	}
	if count >= maxHandles {
		return errors.New("provider " + prefix + " handle capacity reached")
	}
	if o.reserved == nil {
		o.reserved = make(map[string]int)
	}
	o.reserved[prefix]++
	return nil
}
func (o *ownership) release(prefix string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.reserved[prefix]--
}
func (o *ownership) bind(key, owner string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.entries == nil {
		o.entries = make(map[string]string)
	}
	if previous, ok := o.entries[key]; ok {
		// DC replaces the PID entry on a successful start. No transfer of
		// ownership occurs if the same consumer started both processes.
		if owner != "" && previous == owner && strings.HasPrefix(key, "pid:") {
			return nil
		}
		o.entries[key] = ""
		return errors.New("recycled DC handle invalidated")
	}
	o.entries[key] = owner
	return nil
}
func (o *ownership) check(key, owner string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if owner == "" || o.entries[key] != owner {
		return errors.New("handle not owned by this consumer")
	}
	return nil
}

// Search IDs contain a generation-local monotonic counter in pinned DC 0.3.5.
// Unlike OS PIDs they cannot be reissued during that provider lifetime.
// Reclaim only on authoritative absence, never on elapsed time or completion.
func (o *ownership) reconcileSearches(present map[string]bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for k := range o.entries {
		if strings.HasPrefix(k, "search:") && !present[strings.TrimPrefix(k, "search:")] {
			delete(o.entries, k)
		}
	}
}

func (o *ownership) forgetSearch(key string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if strings.HasPrefix(key, "search:") {
		delete(o.entries, key)
	}
}

func (o *ownership) list(owner, prefix string) []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	result := []string{}
	for k, v := range o.entries {
		if v == owner && strings.HasPrefix(k, prefix) {
			result = append(result, strings.TrimPrefix(k, prefix))
		}
	}
	return result
}

// The upstream terminal map is keyed by a recyclable OS PID. Serialize
// creation against native PID operations, not against other independent
// handle reads, searches or file calls. Waiters obey request cancellation.
func (o *ownership) enterProvider(ctx context.Context, name string, stable bool) (func(), error) {
	if stable && handlePrefix(name) == "pid:" {
		return func() {}, nil
	}
	return o.enter(ctx, name)
}
func (o *ownership) enter(ctx context.Context, name string) (func(), error) {
	const capacity = 16
	var weight int64
	search := false
	switch name {
	case "start_process":
		weight = capacity
	case "read_process_output", "interact_with_process", "force_terminate", "list_sessions":
		weight = 1
	case "start_search", "list_searches":
		// A search snapshot must not prune a concurrently created handle.
		weight, search = capacity, true
	default:
		return func() {}, nil
	}
	o.mu.Lock()
	slot := &o.processGate
	if search {
		slot = &o.searchGate
	}
	if *slot == nil {
		*slot = semaphore.NewWeighted(capacity)
	}
	gate := *slot
	o.mu.Unlock()
	if err := gate.Acquire(ctx, weight); err != nil {
		return nil, err
	}
	return func() { gate.Release(weight) }, nil
}

// If DC did not acknowledge process creation, its PID map may have changed
// without telling us. Never authorize a possibly recycled native PID until
// the operator re-establishes a provider generation. Do not restart/kill
// unrelated work automatically; file and search operations remain available.
func (o *ownership) markProcessUncertain() { o.mu.Lock(); o.processUncertain = true; o.mu.Unlock() }
func (o *ownership) checkProcessState(name string) error {
	switch name {
	case "start_process", "read_process_output", "interact_with_process", "force_terminate", "list_sessions":
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.processUncertain {
			return errors.New("DC process creation outcome unknown; re-establish provider generation before using terminal handles")
		}
	}
	return nil
}

// Take the snapshot under the binding lock so a concurrently registered
// session cannot lose ownership to an older snapshot. No RPC is involved.
func (o *ownership) pruneProcesses(snapshot func() map[int]bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	ids := snapshot()
	for key := range o.entries {
		if raw, ok := strings.CutPrefix(key, "pid:"); ok {
			if id, err := strconv.Atoi(raw); err == nil && !ids[id] {
				delete(o.entries, key)
			}
		}
	}
}
