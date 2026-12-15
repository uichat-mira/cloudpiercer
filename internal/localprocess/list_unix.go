//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
)

// ProcessInfo is the native list_processes observation, not an owned
// session or a capability to operate on that process.
type ProcessInfo struct {
	PID                  int
	Command, CPU, Memory string
}

// ListProcesses is for the explicitly host-authorized caller. The
// existing MCP/Device grant will determine whether to expose the tool.
// The host's ps provides the same fields as DC v0.3.5's process.ts.
func ListProcesses(ctx context.Context) ([]ProcessInfo, error) {
	cmd := exec.CommandContext(ctx, "/bin/ps", "-ww", "-A", "-o", "pid=,pcpu=,pmem=,command=")
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	rows := make([]ProcessInfo, 0)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		rows = append(rows, ProcessInfo{PID: pid, CPU: fields[1], Memory: fields[2], Command: strings.Join(fields[3:], " ")})
	}
	return rows, nil
}
