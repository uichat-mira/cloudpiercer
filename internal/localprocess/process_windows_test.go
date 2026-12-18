package localprocess

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const consoleUTF8 = "[Console]::InputEncoding = [Text.UTF8Encoding]::new($false); [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false); "

func windowsSessions(t *testing.T) *Sessions {
	t.Helper()
	s := NewSessions()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return s
}
func windowsShell(t *testing.T, script string) ShellOptions {
	t.Helper()
	return ShellOptions{Command: consoleUTF8 + script, Dir: t.TempDir(), Env: os.Environ()}
}

// On failure close the started process before TempDir's cleanup runs.
// The owner cleanup remains the final backstop, and an unsuccessful stop
// is still a test failure.
func cleanupFailedWindowsProcess(t *testing.T, p *Process) {
	t.Helper()
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := p.Stop(ctx); err != nil {
			t.Errorf("failed fixture process cleanup: %v", err)
		}
	})
}

func launchWindows(t *testing.T, s *Sessions, script string) *Process {
	t.Helper()
	return launchWindowsWithin(t, s, script, 5*time.Second)
}

func launchWindowsWithin(t *testing.T, s *Sessions, script string, observation time.Duration) *Process {
	t.Helper()
	started, err := s.Launch(t.Context(), windowsShell(t, script), observation)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Get(started.PID)
	if err != nil {
		t.Fatal(err)
	}
	cleanupFailedWindowsProcess(t, p)
	if started.Status.Prompt != ">>> " || !strings.Contains(started.Output, ">>> ") {
		page, readErr := p.Read(-20, nil)
		t.Fatalf("initial: %+v; retained=%+v; read=%v", started, page, readErr)
	}
	return p
}

func TestWindowsNativeSession(t *testing.T) {
	s := windowsSessions(t)
	p := launchWindows(t, s, "[Console]::Write('>>> '); $line=[Console]::ReadLine(); [Console]::WriteLine('reply:'+$line); [Console]::Error.WriteLine('stderr marker'); [Console]::Write('>>> '); [void][Console]::ReadLine(); exit 7")
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].PID != p.sessionID {
		t.Fatal(list, err)
	}
	page, err := s.ReadOutput(t.Context(), p.sessionID, 0, nil, time.Second)
	if err != nil || len(page.Lines) != 1 || page.Lines[0] != ">>> " {
		t.Fatal(page, err)
	}
	page, err = s.ReadOutput(t.Context(), p.sessionID, 0, nil, 50*time.Millisecond)
	if err != nil || len(page.Lines) != 0 {
		t.Fatal(page, err)
	}
	reply, err := s.Interact(t.Context(), p.sessionID, "晨光 🙂", true, 3*time.Second, 1000)
	if err != nil || reply.TimedOut || !strings.Contains(reply.Output, "reply:晨光 🙂") || !strings.Contains(reply.Output, "stderr marker") {
		t.Fatal(reply, err)
	}
	if err := p.Send(t.Context(), "done"); err != nil {
		t.Fatal(err)
	}
	result, err := p.Wait(t.Context())
	if err != nil || !result.CodeKnown || result.Code != 7 || result.Cause != nil {
		t.Fatal(result, err)
	}
	page, err = s.ReadOutput(t.Context(), p.sessionID, -6, nil, time.Second)
	if err != nil || page.Exit == nil || page.Exit.Code != 7 || !strings.Contains(strings.Join(page.Lines, "\n"), "reply:晨光 🙂") {
		t.Fatal(page, err)
	}
	list, err = s.List()
	if err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	ok, err := s.ForceTerminate(t.Context(), p.sessionID)
	if err != nil || ok {
		t.Fatal(ok, err)
	}
	t.Log("real PowerShell: initial prompt, input, UTF-8, separate streams, timed read, exit 7, retained history")
}

func TestWindowsNativeCancelAndTerminate(t *testing.T) {
	s := windowsSessions(t)
	p := launchWindows(t, s, "[Console]::Write('>>> '); Start-Sleep -Seconds 60")
	sibling := launchWindows(t, s, "[Console]::Write('>>> '); [void][Console]::ReadLine(); exit 0")
	// The target does not read; an input far larger than its pipe must
	// honor cancellation rather than hanging the session goroutine.
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if err := p.Send(ctx, strings.Repeat("x", 2<<20)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("blocked input", err)
	}
	r, err := p.Stop(t.Context())
	if err != nil || !r.Reaped || !errors.Is(r.Cause, context.Canceled) {
		t.Fatal(r, err)
	}
	if err := sibling.Send(t.Context(), "alive"); err != nil {
		t.Fatal(err)
	}
	if r, err := sibling.Wait(t.Context()); err != nil || r.Code != 0 {
		t.Fatal(r, err)
	}
	t.Log("blocked 2 MiB input canceled; stopped real process; independent sibling survived")
}

func TestWindowsNativeProcessTree(t *testing.T) {
	s := windowsSessions(t)
	// Avoid management module initialization on a fresh user profile.
	// Keep a real descendant and verify its OS handle signals termination.
	p := launchWindowsWithin(t, s, "$info=[Diagnostics.ProcessStartInfo]::new([IO.Path]::Combine($PSHOME,'powershell.exe'),'-NoProfile -Command [Threading.Thread]::Sleep(60000)'); $info.UseShellExecute=$false; $info.CreateNoWindow=$true; $child=[Diagnostics.Process]::Start($info); [Console]::WriteLine($child.Id); [Console]::Write('>>> '); [Threading.Thread]::Sleep(60000)", 20*time.Second)
	page, err := p.Read(-4, nil)
	if err != nil || len(page.Lines) < 2 {
		t.Fatal(page, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(page.Lines[0]))
	if err != nil || pid <= 0 || pid == p.PID() {
		t.Fatal(page, err)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	ok, err := s.ForceTerminate(t.Context(), p.sessionID)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	state, err := windows.WaitForSingleObject(h, 2000)
	if err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatal("descendant still alive", state, err)
	}
	t.Log("taskkill /T /F reaped actual child as well as owned root")
}

func TestWindowsNativeListProcesses(t *testing.T) {
	rows, err := ListProcesses(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.PID == os.Getpid() {
			if row.Command == "" || row.CPU != "n/a" || row.Memory == "" {
				t.Fatal(row)
			}
			t.Log(row)
			return
		}
	}
	t.Fatal("current test process absent from native tasklist")
}

func TestWindowsCmdQuoting(t *testing.T) {
	s := windowsSessions(t)
	start, err := s.Launch(t.Context(), ShellOptions{Shell: "cmd.exe", Command: "echo \"path with spaces\" & exit /b 7", Dir: t.TempDir(), Env: os.Environ()}, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Get(start.PID)
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Wait(t.Context())
	if err != nil || r.Code != 7 {
		t.Fatal(r, err)
	}
	page, err := p.Read(-4, nil)
	if err != nil || !strings.Contains(strings.Join(page.Lines, "\n"), "\"path with spaces\"") {
		t.Fatal(page, err)
	}
}

func TestWindowsPipeDeadlines(t *testing.T) {
	host, child, err := processPipe(false)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	defer child.Close()
	if err := host.SetWriteDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Write(make([]byte, 2<<20)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("write deadline", err)
	}
	r, w, err := processPipe(true)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if err := r.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("read deadline", err)
	}
}
