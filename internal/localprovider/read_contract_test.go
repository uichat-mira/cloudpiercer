//go:build linux || darwin || windows

package localprovider

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestReadContractDifferential requires the live REL-031 oracle. Compare the
// public result, including structured content and tool vs transport errors.
func TestReadContractDifferential(t *testing.T) {
	if os.Getenv("CP_DC_ORACLE") == "" {
		t.Skip("live differential requires CP_DC_ORACLE=1 and the pinned REL-031 checkout")
	}
	if os.Getenv("CP_DC_ORACLE") != "1" {
		t.Fatal("CP_DC_ORACLE must be 1")
	}
	dc, dcRoot := upstreamSession(t)
	goClient, goRoot := open(t, "read_file")
	for _, root := range []string{dcRoot, goRoot} {
		seed(t, root, "fixture.txt", "alpha\r\nbeta\r\n")
	}
	for _, tc := range []struct {
		name      string
		options   map[string]any
		wantError bool
	}{
		{"llm", map[string]any{"origin": "llm"}, false},
		{"ui", map[string]any{"origin": "ui"}, false},
		{"bad-origin", map[string]any{"origin": "bad"}, true},
		{"missing", nil, true},
		{"tail", map[string]any{"offset": -1, "length": 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := func(client *mcp.ClientSession, root string) any {
				name := "fixture.txt"
				if tc.name == "missing" {
					name = "missing.txt"
				}
				input := map[string]any{"path": filepath.Join(root, name)}
				for key, value := range tc.options {
					input[key] = value
				}
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: input})
				if err != nil || result == nil {
					t.Fatalf("read_file transport: %v", err)
				}
				if result.IsError != tc.wantError {
					t.Errorf("isError=%v want %v", result.IsError, tc.wantError)
				}
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				// Only the absolute temporary root differs between the two grants.
				prefix, err := json.Marshal(root)
				if err != nil {
					t.Fatal(err)
				}
				var value any
				if err := json.Unmarshal([]byte(strings.ReplaceAll(string(raw), string(prefix[1:len(prefix)-1]), "<root>")), &value); err != nil {
					t.Fatal(err)
				}
				return value
			}
			want := call(dc, dcRoot)
			got := call(goClient, goRoot)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("read_file result differs\nDC: %v\nGo: %v", want, got)
			}
		})
	}
}
