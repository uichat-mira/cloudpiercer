package owner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/webui"
)

func TestOwnerBrowser(t *testing.T) {
	if os.Getenv("CLOUDPIERCER_PLAYWRIGHT_MODULE") == "" || os.Getenv("CLOUDPIERCER_CHROME") == "" {
		t.Skip("browser opt-in; see docs/web-ui.md")
	}
	o, _, _ := fixture(t)
	mux := http.NewServeMux()
	webui.Register(mux, webui.Page{OwnerEnabled: true}, nil)
	o.Register(mux)
	srv := httptest.NewUnstartedServer(http.NewCrossOriginProtection().Handler(mux))
	o.origin = "https://" + srv.Listener.Addr().String()
	srv.StartTLS()
	defer srv.Close()
	raw, err := os.ReadFile(o.bootstrapPath)
	if err != nil {
		t.Fatal(err)
	}
	out := os.Getenv("CLOUDPIERCER_BROWSER_EVIDENCE")
	if out == "" {
		out = t.TempDir()
	}
	if err = os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	out, err = filepath.Abs(out)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../scripts/owner-browser.cjs", srv.URL, out)
	// Synthetic initialization token, sent on stdin, never command line or log.
	cmd.Stdin = strings.NewReader(strings.TrimSpace(string(raw)))
	log, err := cmd.CombinedOutput()
	t.Logf("%s", log)
	if err != nil {
		t.Fatal(err)
	}
}
