//go:build linux || darwin || windows

package localprovider

import (
	"context"
	"errors"
	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Directly exercise the narrow publication boundary, independent of SDK
// notification timing. Both cases use a real retained dcgrant snapshot.
func TestCanceledPreview(t *testing.T) {
	for _, tools := range [][]string{searchNames, {"start_search", "list_searches", "get_more_search_results"}} {
		g, root := prepare(t, tools...)
		seed(t, root, "file.txt", "hit")
		id, err := g.StartFileSearch(t.Context(), ".", localfs.FileQuery{Pattern: "*.txt"})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if p, err := (operations{g}).preview(ctx, id); p != nil || !errors.Is(err, context.Canceled) {
			t.Fatal("published after cancellation", p, err)
		}
		ids, err := g.ListSearches(t.Context())
		if err != nil || slices.Contains(ids, id) == slices.Contains(tools, "stop_search") {
			t.Fatal("snapshot cleanup didn't honor grant", err)
		}
	}
}

// Hold a real tools/call at the SDK receive boundary. Release only when the
// client's cancellation reaches the server, then run the real handler. No
// delay, replacement tool or production test hook is needed.
func TestCancellationThroughSDK(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input args
	}{
		{"edit_block", args{"file_path": "file.txt", "old_string": "unchanged", "new_string": "changed"}},
		{"start_search", args{"path": ".", "pattern": "*.txt"}},
		{"read_multiple_files", args{"paths": []string{"file.txt"}}},
		{"list_directory", args{"path": "."}},
		{"get_file_info", args{"path": "file.txt"}},
		{"write_file", args{"path": "file.txt", "content": "changed", "mode": "rewrite"}},
		{"create_directory", args{"path": "created/leaf"}},
		{"move_file", args{"source": "file.txt", "destination": "moved.txt"}},
	} {
		name := tc.name
		t.Run(name, func(t *testing.T) {
			g, root := prepare(t, slices.Concat(names, extraReads, changes)...)
			path := seed(t, root, "file.txt", "unchanged")
			s, err := newServer(g)
			if err != nil {
				t.Fatal(err)
			}
			entered, handled := make(chan struct{}), make(chan error, 1)
			limit, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
					r, ok := req.(*mcp.CallToolRequest)
					if !ok || r.Params.Name != name {
						return next(ctx, method, req)
					}
					close(entered)
					select {
					case <-ctx.Done():
					case <-limit.Done():
						return nil, limit.Err()
					}
					result, err := next(ctx, method, req)
					handled <- err
					return result, err
				}
			})
			cs, closePair, err := connect(limit, s)
			if err != nil {
				t.Fatal(err)
			}
			defer closePair()
			ctx, cancel := context.WithCancel(limit)
			defer cancel()
			called := make(chan error, 1)
			go func() {
				_, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: tc.input})
				called <- err
			}()
			select {
			case <-entered:
				if !strings.HasSuffix(call(t, cs, "read_file", args{"path": "file.txt"}, false), "\n\nunchanged") {
					t.Fatal("sibling request contaminated")
				}
				cancel()
			case <-limit.Done():
				t.Fatal("no SDK request")
			}
			for _, done := range []chan error{called, handled} {
				select {
				case err := <-done:
					if !errors.Is(err, context.Canceled) {
						t.Fatal("expected client and handler cancellation", err)
					}
				case <-limit.Done():
					t.Fatal("cancellation did not propagate")
				}
			}
			if contents(t, path) != "unchanged" || call(t, cs, "list_searches", nil, false) != "No active searches." ||
				!strings.HasSuffix(call(t, cs, "read_file", args{"path": "file.txt"}, false), "\n\nunchanged") {
				t.Fatal("cancellation affected the file, snapshot or next request")
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 || entries[0].Name() != "file.txt" {
				t.Fatal("cancellation changed directory entries", err)
			}
		})
	}
}
