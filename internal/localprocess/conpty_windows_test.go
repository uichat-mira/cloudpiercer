package localprocess

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/uichat-mira/cloudpiercer/internal/localsession"
)

func launchConPTY(t *testing.T, s *Sessions, script string) (*Process, string) {
	t.Helper()
	opt := windowsShell(t, script)
	opt.PTY = &pty.Winsize{Rows: 37, Cols: 91}
	opt.Env = append(opt.Env, "CP_CONPTY_FIXTURE=present")
	start, err := s.Launch(t.Context(), opt, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Get(start.PID)
	if err != nil {
		t.Fatal(err)
	}
	cleanupFailedWindowsProcess(t, p)
	return p, start.Output
}

// ConPTY can render a trailing blank as CUF rather than a literal space.
// Check the existing published VT prompt, not a byte substring of the
// terminal transport. Keep raw output for the independent content checks.
func conPTYWaitText(t *testing.T, p *Process, initial, want string) string {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		status, err := p.Status()
		if err != nil {
			t.Fatal(err)
		}
		page, err := p.Read(-40, nil)
		if err != nil {
			t.Fatal(err)
		}
		text := initial + strings.Join(page.Lines, "\n")
		if status.Prompt == want && strings.Contains(text, strings.TrimSpace(want)) {
			return text
		}
		if page.Exit != nil || time.Now().After(deadline) {
			t.Fatalf("wait for visible %q: status=%+v raw=%q exit=%+v", want, status, text, page.Exit)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Windows 10 19043 PowerShell 5.1 ReadLine with UTF-8 input encoding
// returns replacement characters for non-ASCII console input. ReadKey
// verifies actual Unicode console key events rather than redirected bytes.
func TestWindowsConPTYInteraction(t *testing.T) {
	s := windowsSessions(t)
	p, initial := launchConPTY(t, s, "[Console]::WriteLine('size:'+[Console]::WindowWidth+'x'+[Console]::WindowHeight); [Console]::WriteLine('env:'+$env:CP_CONPTY_FIXTURE); [Console]::Write('>>> '); $line=''; while($true){$k=[Console]::ReadKey($false); if($k.Key -eq 'Enter'){break}; $line+=$k.KeyChar}; [Console]::WriteLine(); [Console]::WriteLine('reply:'+$line); [Console]::Error.WriteLine('stderr marker'); [Console]::WriteLine('final marker'); exit 7")
	initial = conPTYWaitText(t, p, initial, ">>> ")
	if !strings.Contains(initial, "size:91x37") || !strings.Contains(initial, "env:present") {
		t.Fatal(initial)
	}
	if err := p.Send(t.Context(), "晨光 42"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	r, err := p.Wait(ctx)
	if err != nil || !r.Reaped || !r.CodeKnown || r.Code != 7 || r.Cause != nil {
		t.Fatal(r, err)
	}
	page, err := p.Read(-40, nil)
	text := strings.Join(page.Lines, "\n")
	if err != nil || page.Exit == nil || !strings.Contains(text, "reply:晨光 42") || !strings.Contains(text, "stderr marker") || !strings.Contains(text, "final marker") {
		t.Fatalf("retained ConPTY: %q exit=%+v err=%v", text, page.Exit, err)
	}
	t.Logf("actual 91x37 console, explicit environment, unicode input, merged stderr, final output and exit 7")
}
func TestWindowsConPTYStop(t *testing.T) {
	s := windowsSessions(t)
	p, initial := launchConPTY(t, s, "[Console]::Write('>>> '); Start-Sleep -Seconds 60")
	conPTYWaitText(t, p, initial, ">>> ")
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	r, err := p.Stop(ctx)
	if err != nil || !r.Reaped || !errors.Is(r.Cause, context.Canceled) {
		t.Fatal(r, err)
	}
	status, err := p.Status()
	if err != nil || status.Phase != localsession.Finished {
		t.Fatal(status, err)
	}
}
func TestWindowsConPTYBadSize(t *testing.T) {
	s := windowsSessions(t)
	opt := windowsShell(t, "exit 0")
	opt.PTY = &pty.Winsize{Rows: 0, Cols: 80}
	if _, err := s.Launch(t.Context(), opt, time.Second); err == nil {
		t.Fatal("invalid ConPTY size accepted")
	}
	list, err := s.List()
	if err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

func TestWindowsConPTYReadLineAndDrain(t *testing.T) {
	s := windowsSessions(t)
	p, initial := launchConPTY(t, s, "[Console]::Write('>>> '); $line=[Console]::ReadLine(); [Console]::WriteLine('reply:'+$line); 1..300 | ForEach-Object { [Console]::WriteLine('line '+$_) }; [Console]::WriteLine('last output marker'); exit 3")
	conPTYWaitText(t, p, initial, ">>> ")
	if err := p.Send(t.Context(), "test 42"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	r, err := p.Wait(ctx)
	if err != nil || !r.CodeKnown || r.Code != 3 {
		t.Fatal(r, err)
	}
	page, err := p.Read(-400, nil)
	text := strings.Join(page.Lines, "\n")
	if err != nil || page.Exit == nil || !strings.Contains(text, "reply:test 42") || !strings.Contains(text, "last output marker") {
		t.Fatalf("drain markers missing: reply=%t final=%t exit=%+v err=%v", strings.Contains(text, "reply:test 42"), strings.Contains(text, "last output marker"), page.Exit, err)
	}
}

func TestWindowsConPTYContinuousInteraction(t *testing.T) {
	s := windowsSessions(t)
	p, initial := launchConPTY(t, s, "1..3 | ForEach-Object { [Console]::Write('>>> '); $line=[Console]::ReadLine(); [Console]::WriteLine('reply:'+$line) }; exit 7")
	conPTYWaitText(t, p, initial, ">>> ")
	for _, input := range []string{"turn-1", "turn-2", "turn-3"} {
		reply, err := s.Interact(t.Context(), p.sessionID, input, true, 2*time.Second, 100)
		if err != nil || reply.TimedOut || !strings.Contains(reply.Output, "reply:"+input) {
			t.Fatalf("input %q: %+v %v", input, reply, err)
		}
		t.Logf("input %q: prompt=%q timeout=%v", input, reply.Status.Prompt, reply.TimedOut)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	r, err := p.Wait(ctx)
	if err != nil || r.Code != 7 {
		t.Fatal(r, err)
	}
	page, err := p.Read(-40, nil)
	if err != nil || !strings.Contains(strings.Join(page.Lines, "\n"), "reply:turn-3") {
		t.Fatal(page, err)
	}
}
