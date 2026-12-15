//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
)

func TestNativeFailedTerminationCanRetry(t *testing.T) {
	p := launch(t, ownerForTest(t), "printf '>>> '; while IFS= read -r line; do printf 'reply:%s\\n>>> ' \"$line\"; done")
	waitForText(t, p, ">>> ")
	failure := errors.New("fixture tree scan and root signal failed")
	p.life.mu.Lock()
	p.life.terminate = func(*os.Process) (bool, error) { return false, failure }
	p.life.mu.Unlock()
	if _, err := p.Stop(t.Context()); !errors.Is(err, failure) {
		t.Fatal("failure not returned", err)
	}
	status, err := p.Status()
	if err != nil || status.Phase != localsession.Attached {
		t.Fatal("live session lost", status, err)
	}
	reply := interact(t, p, "alive")
	if reply.TimedOut || reply.Output != "reply:alive" {
		t.Fatal(reply)
	}
	p.life.mu.Lock()
	p.life.terminate = terminateTree
	p.life.mu.Unlock()
	r, err := p.Stop(t.Context())
	if err != nil || !r.Reaped || !errors.Is(r.Cause, context.Canceled) {
		t.Fatal(r, err)
	}
	t.Log("injected OS termination failure; real process remained readable and interactive; second attempt reaped it")
}
