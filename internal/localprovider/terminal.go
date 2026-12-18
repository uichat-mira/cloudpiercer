//go:build windows || darwin || (linux && !android)

// Response vocabulary adapted from DC v0.3.5
// src/tools/improved-process-tools.ts and src/tools/process.ts,
// d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b, MIT © 2024-2025
// Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel019 for provenance.
package localprovider

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uichat-mira/cloudpiercer/internal/localprocess"
	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

// One generation owns the existing native Sessions. Consumer authorization
// and generation binding stay with the existing Gateway.
type terminalOperations struct {
	sessions *localprocess.Sessions
	dir      string
	env      []string
}

func (op *terminalOperations) register(s *mcp.Server, t *mcp.Tool) bool {
	switch t.Name {
	case "start_process":
		t.Description = "Start a native shell process and wait for initial output or a prompt; use the returned session PID for later terminal operations, not the diagnostic OS PID. The virtual node:local mode is not supported."
		s.AddTool(t, op.start)
	case "read_process_output":
		t.Description = "Read retained process output by PID. Offset zero continues, positive offsets are absolute, negative offsets read from the tail."
		s.AddTool(t, op.read)
	case "interact_with_process":
		t.Description = "Send input to an active process and optionally wait for output or a fresh prompt."
		s.AddTool(t, op.interact)
	case "kill_process":
		t.Description = "Terminate a process by PID. For an active terminal session, stop its process tree."
		s.AddTool(t, op.kill)
	case "force_terminate":
		t.Description = "Stop an active owned process and its process tree."
		s.AddTool(t, op.stop)
	case "list_sessions":
		t.Description = "List active terminal sessions."
		s.AddTool(t, op.list)
	case "list_processes":
		t.Description = "List running OS processes. This does not grant access to their terminal sessions."
		s.AddTool(t, op.listProcesses)
	default:
		return false
	}
	return true
}

func waitDuration(ms int64) time.Duration {
	// The native session layer owns the 50-second observation ceiling.
	// Keep one extra millisecond to preserve its wait-capped indication,
	// while avoiding overflow on a large caller-supplied number.
	return time.Duration(min(ms, outputlog.MaxWait.Milliseconds()+1)) * time.Millisecond
}
func timing(text string, verbose bool, start time.Time) string {
	if verbose {
		return text + fmt.Sprintf("\n\n📊 Timing: %dms", time.Since(start).Milliseconds())
	}
	return text
}
func processStatus(pid int, s localsession.Status) string {
	if s.Phase == localsession.Finished || s.Phase == localsession.Draining {
		return fmt.Sprintf("\n✅ Process %d has finished execution", pid)
	}
	if s.Prompt != "" {
		return fmt.Sprintf("\n🔄 Process %d is waiting for input (detected: %q)", pid, strings.TrimSpace(s.Prompt))
	}
	return ""
}
func (op *terminalOperations) start(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	now := time.Now()
	var a struct {
		Command string `json:"command"`
		Timeout *int64 `json:"timeout_ms"`
		Shell   string `json:"shell"`
		Verbose bool   `json:"verbose_timing"`
		Origin  string `json:"origin"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if a.Timeout == nil || *a.Timeout < 0 || strings.TrimSpace(a.Command) == "" || a.Origin != "" && a.Origin != "llm" && a.Origin != "ui" {
		return answer("", fs.ErrInvalid)
	}
	if strings.TrimSpace(a.Command) == "node:local" {
		return answer("", errors.ErrUnsupported)
	}
	r, err := op.sessions.Launch(ctx, localprocess.ShellOptions{Command: a.Command, Shell: a.Shell, Dir: op.dir, Env: op.env}, waitDuration(*a.Timeout))
	if err != nil {
		if r.PID != 0 {
			return nil, fmt.Errorf("native process started but initial observation failed: %w", err)
		}
		return answerWithFallback("", err, "Error starting native process.")
	}
	status := processStatus(r.PID, r.Status)
	if status == "" {
		status = "\n⏳ Process is running. Use read_process_output to get more output."
	}
	return answer(timing(fmt.Sprintf("Process started with PID %d (shell: %s, OS PID: %d)\nInitial output:\n%s%s", r.PID, r.Shell, r.OSPID, r.Output, status), a.Verbose, now), nil)
}

func (op *terminalOperations) read(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	now := time.Now()
	a := struct {
		PID     int   `json:"pid"`
		Timeout int64 `json:"timeout_ms"`
		Offset  int   `json:"offset"`
		Length  *int  `json:"length"`
		Verbose bool  `json:"verbose_timing"`
	}{Timeout: 5000}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if a.PID <= 0 || a.Timeout < 0 || a.Length != nil && *a.Length < 0 {
		return answer("", fs.ErrInvalid)
	}
	// MCP progress describes the actual read phase, not an invented
	// percentage of command execution. It is optional, never an approval.
	if token := req.Params.GetProgressToken(); token != nil {
		if _, err := op.sessions.Get(a.PID); err != nil {
			return answerWithFallback("", err, fmt.Sprintf("No session found for PID %d", a.PID))
		}
		if err := req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Progress: 0, Message: "Reading process output"}); err != nil {
			return nil, err
		}
	}
	r, err := op.sessions.ReadOutput(ctx, a.PID, a.Offset, a.Length, waitDuration(a.Timeout))
	if err != nil {
		return answerWithFallback("", err, fmt.Sprintf("No session found or unable to read output for PID %d", a.PID))
	}
	var b strings.Builder
	n := len(r.Lines)
	switch {
	case a.Offset < 0:
		fmt.Fprintf(&b, "[Reading last %d lines (total: %d lines)]", n, r.TotalLines)
	case a.Offset == 0 && r.Remaining == 0:
		fmt.Fprintf(&b, "[Reading %d new lines (total: %d lines)]", n, r.TotalLines)
	case a.Offset == 0:
		fmt.Fprintf(&b, "[Reading %d new lines from line %d (total: %d lines, %d remaining)]", n, r.ReadFrom, r.TotalLines, r.Remaining)
	default:
		fmt.Fprintf(&b, "[Reading %d lines from line %d (total: %d lines, %d remaining)]", n, r.ReadFrom, r.TotalLines, r.Remaining)
	}
	if r.EvictedLines > 0 {
		fmt.Fprintf(&b, "\n[WARNING: output exceeded the 50MB buffer cap; the %d earliest lines were evicted and cannot be read. Line numbers and totals refer to the retained buffer only]", r.EvictedLines)
	}
	out := strings.Join(r.Lines, "\n")
	if out == "" {
		out = "(No output in requested range)"
	}
	fmt.Fprintf(&b, "\n\n%s", out)
	if r.Exit != nil {
		ending := fmt.Sprintf("exit code %d", r.Exit.Code)
		if r.Exit.Signal != "" {
			ending = "signal " + r.Exit.Signal
		}
		fmt.Fprintf(&b, "\n✅ Process completed with %s (runtime: %.2fs)", ending, float64(r.Exit.RuntimeMS)/1000)
	} else if p, e := op.sessions.Get(a.PID); e == nil {
		if st, e := p.Status(); e == nil && st.Prompt != "" {
			b.WriteString(processStatus(a.PID, st))
		}
	}
	return answer(timing(b.String(), a.Verbose, now), nil)
}

func (op *terminalOperations) interact(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	now := time.Now()
	a := struct {
		PID     int     `json:"pid"`
		Input   *string `json:"input"`
		Timeout int64   `json:"timeout_ms"`
		Wait    bool    `json:"wait_for_prompt"`
		Verbose bool    `json:"verbose_timing"`
	}{Timeout: 8000, Wait: true}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if a.PID <= 0 || a.Input == nil || a.Timeout < 0 {
		return answer("", fs.ErrInvalid)
	}
	r, err := op.sessions.Interact(ctx, a.PID, *a.Input, a.Wait, waitDuration(a.Timeout), 1000)
	if err != nil {
		return answerWithFallback("", err, fmt.Sprintf("Error interacting with process %d. Input outcome may be unknown.", a.PID))
	}
	if !a.Wait {
		return answer(timing(fmt.Sprintf("✅ Input sent to process %d. Use read_process_output to get the response.", a.PID), a.Verbose, now), nil)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "✅ Input executed in process %d", a.PID)
	if strings.TrimSpace(r.Output) != "" {
		fmt.Fprintf(&b, ":\n\n📤 Output:\n%s", r.Output)
	} else {
		b.WriteString(".\n📭 (No output produced)")
	}
	if status := processStatus(a.PID, r.Status); status != "" {
		b.WriteString("\n\n" + status)
	} else if r.WaitCapped {
		b.WriteString("\n⏱️ Response may be incomplete (50s observation ceiling reached; use read_process_output)")
	} else if r.TimedOut {
		b.WriteString("\n⏱️ Response may be incomplete (timeout reached)")
	}
	if r.Truncated {
		fmt.Fprintf(&b, "\n\n⚠️ Output truncated: showing %d of %d lines (%d hidden). Use read_process_output with offset/length for full output.", r.ShownLines, r.TotalLines, r.TotalLines-r.ShownLines)
	}
	return answer(timing(b.String(), a.Verbose, now), nil)
}

func (op *terminalOperations) stop(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		PID int `json:"pid"`
	}
	if err := decode(ctx, req, &a); err != nil {
		return answer("", err)
	}
	if a.PID <= 0 {
		return answer("", fs.ErrInvalid)
	}
	ok, err := op.sessions.ForceTerminate(ctx, a.PID)
	if err != nil {
		return answerWithFallback("", err, "Process termination failed or could not be confirmed.")
	}
	if !ok {
		return answer(fmt.Sprintf("No active session found for PID %d", a.PID), nil)
	}
	return answer(fmt.Sprintf("Successfully initiated termination of session %d", a.PID), nil)
}
func (op *terminalOperations) list(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := decode(ctx, req, &struct{}{}); err != nil {
		return answer("", err)
	}
	rows, err := op.sessions.List()
	if err != nil {
		return answer("", err)
	}
	if len(rows) == 0 {
		return answer("No active sessions", nil)
	}
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, fmt.Sprintf("PID: %d, Blocked: %t, Runtime: %ds", row.PID, row.Status.Prompt != "", int64(row.Status.Elapsed.Round(time.Second)/time.Second)))
	}
	return answer(strings.Join(lines, "\n"), nil)
}
func (op *terminalOperations) listProcesses(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := decode(ctx, req, &struct{}{}); err != nil {
		return answer("", err)
	}
	rows, err := localprocess.ListProcesses(ctx)
	if err != nil {
		return answer("", err)
	}
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, fmt.Sprintf("PID: %d, Command: %s, CPU: %s, Memory: %s", row.PID, row.Command, row.CPU, row.Memory))
	}
	return answer(strings.Join(lines, "\n"), nil)
}

func (op *terminalOperations) kill(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a struct {
		PID int32 `json:"pid"`
	}
	if err := decode(ctx, req, &a); err != nil || a.PID <= 0 {
		return answer("", fs.ErrInvalid)
	}
	pid := int(a.PID)
	found, err := op.sessions.TerminateByOSPID(ctx, pid)
	if err == nil && !found {
		err = localprocess.TerminatePID(ctx, pid)
	}
	if err != nil {
		return answerWithFallback("", err, "Error: Failed to kill process: "+err.Error())
	}
	return answer(fmt.Sprintf("Successfully terminated process %d", pid), nil)
}
