package localprovider

import (
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUIFileOperations(t *testing.T) {
	cs, root := open(t, "read_file", "list_directory", "write_file", "edit_block")
	call(t, cs, "write_file", args{"path": "note", "origin": "ui", "content": "alpha", "mode": "rewrite"}, false)
	call(t, cs, "edit_block", args{"file_path": "note", "origin": "ui", "old_string": "alpha", "new_string": "beta"}, false)
	checkFiles(t, root, map[string]*string{"note": new("beta")})
	for tool, path := range map[string]string{"read_file": "note", "list_directory": "."} {
		r, e := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args{"path": path, "origin": "ui"}})
		if e != nil || r.IsError || r.StructuredContent == nil || len(r.Content) != 1 {
			t.Fatalf("%s %v %v", tool, r, e)
		}
		if !strings.Contains(r.Content[0].(*mcp.TextContent).Text, map[string]string{"read_file": "beta", "list_directory": "note"}[tool]) {
			t.Fatal(r)
		}
	}
}

func TestURLRead(t *testing.T) {
	cs, _ := open(t, "read_file")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.Redirect(w, r, "/text", 302)
		case "/text":
			fmt.Fprint(w, "actual text")
		case "/image":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("image"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if got := call(t, cs, "read_file", args{"path": srv.URL, "isUrl": true}, false); got != "actual text" {
		t.Fatal(got)
	}
	if got := call(t, cs, "read_file", args{"path": srv.URL + "/404", "isUrl": true}, true); !strings.Contains(got, "404") {
		t.Fatal(got)
	}
	r, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_file", Arguments: args{"path": srv.URL + "/image", "isUrl": true}})
	if err != nil || r.IsError || len(r.Content) != 2 {
		t.Fatal(r, err)
	}
	image := r.Content[1].(*mcp.ImageContent)
	if image.MIMEType != "image/png" || string(image.Data) != "image" {
		t.Fatal(image)
	}
}
