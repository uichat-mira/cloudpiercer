package localprovider

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/localprocess"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestKillProcessOutsideSession(t *testing.T) {
	if os.Getenv("CP_KILL_FIXTURE") == "1" {
		time.Sleep(30 * time.Second)
		return
	}
	g, _ := prepare(t, "read_file")
	g.Tools = []string{"kill_process"}
	g.HostExecution = true
	sessions := localprocess.NewSessions()
	defer sessions.Close(t.Context())
	server, err := newServerWithTerminal(g, &terminalOperations{sessions: sessions})
	if err != nil {
		t.Fatal(err)
	}
	client, closePair, err := connect(t.Context(), server)
	if err != nil {
		t.Fatal(err)
	}
	defer closePair()
	for _, pid := range []any{0, -1, 0.5, 4294967297} {
		r, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "kill_process", Arguments: args{"pid": pid}})
		if err != nil || !r.IsError {
			t.Fatalf("invalid PID %v: %v %v", pid, r, err)
		}
	}
	child := exec.Command(os.Args[0], "-test.run=^TestKillProcessOutsideSession$")
	child.Env = append(os.Environ(), "CP_KILL_FIXTURE=1")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Process.Kill()
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	call(t, client, "kill_process", args{"pid": child.Process.Pid}, false)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("fixture exited normally")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("child still alive")
	}
}
