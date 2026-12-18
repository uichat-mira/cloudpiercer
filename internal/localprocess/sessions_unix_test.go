//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
)

func TestNativeSessionSet(t *testing.T) {
	s := NewSessions()
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	dir := t.TempDir()
	opt := ShellOptions{Shell: "/bin/sh", Dir: dir, Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}, Command: "printf '>>> '; IFS= read -r line; printf 'reply:%s\\n' \"$line\""}
	first, err := s.Launch(t.Context(), opt, 2*time.Second)
	if err != nil || first.Status.Prompt != ">>> " || first.Output != ">>> " {
		t.Fatal(first, err)
	}
	second, err := s.Launch(t.Context(), opt, 2*time.Second)
	if err != nil || second.PID == first.PID || second.Status.Prompt != ">>> " {
		t.Fatal(second, err)
	}
	list, err := s.List()
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	a, err := s.Get(first.PID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Get(second.PID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	list, err = s.List()
	if err != nil || len(list) != 1 || list[0].PID != second.PID || second.OSPID != b.PID() {
		t.Fatal(list, err)
	}
	if _, err := s.Get(first.PID); err != nil {
		t.Fatal("completed session missing", err)
	}
	if _, err := s.Get(-1); !errors.Is(err, ErrNoSession) {
		t.Fatal(err)
	}
	if err := b.Send(t.Context(), "alive"); err != nil {
		t.Fatal(err)
	}
	if r, err := b.Wait(t.Context()); err != nil || r.Code != 0 {
		t.Fatal(r, err)
	}
	page, err := b.Read(-2, nil)
	if err != nil || page.Exit == nil || !strings.Contains(strings.Join(page.Lines, "\n"), "reply:alive") {
		t.Fatal(page, err)
	}
	list, err = s.List()
	if err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

func TestInitialWaitCeilingKeepsProcess(t *testing.T) {
	p := launch(t, ownerForTest(t), "printf 'running\\n'; IFS= read -r line; exit 7")
	initial, err := p.initial(t.Context(), time.Second, 150*time.Millisecond)
	if err != nil || !initial.WaitCapped || initial.Status.Phase != localsession.Attached || initial.Output != "running\n" {
		t.Fatal(initial, err)
	}
	if err := p.Send(t.Context(), "go"); err != nil {
		t.Fatal(err)
	}
	if r, err := p.Wait(t.Context()); err != nil || r.Code != 7 {
		t.Fatal(r, err)
	}
}

func TestNativeHostToolSemantics(t *testing.T) {
	s := NewSessions()
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	dir := t.TempDir()
	started, err := s.Launch(t.Context(), ShellOptions{Shell: "/bin/sh", Dir: dir, Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}, Command: "printf '>>> '; IFS= read -r line; printf 'one\\ntwo\\nthree\\n>>> '; IFS= read -r line"}, 2*time.Second)
	if err != nil || started.Status.Prompt != ">>> " {
		t.Fatal(started, err)
	}
	pid := started.PID
	page, err := s.ReadOutput(t.Context(), pid, 0, nil, time.Second)
	if err != nil || len(page.Lines) != 1 || page.Lines[0] != ">>> " {
		t.Fatal(page, err)
	}
	page, err = s.ReadOutput(t.Context(), pid, 0, nil, 50*time.Millisecond)
	if err != nil || len(page.Lines) != 0 {
		t.Fatal("read timeout must return empty page", page, err)
	}
	reply, err := s.Interact(t.Context(), pid, "go", true, time.Second, 2)
	if err != nil || reply.TimedOut || !reply.Truncated || reply.TotalLines != 3 || reply.ShownLines != 2 || reply.Output != "one\ntwo" {
		t.Fatal(reply, err)
	}
	page, err = s.ReadOutput(t.Context(), pid, -5, nil, time.Second)
	if err != nil || !strings.Contains(strings.Join(page.Lines, "\n"), "three") {
		t.Fatal(page, err)
	}
	ok, err := s.ForceTerminate(t.Context(), pid)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	ok, err = s.ForceTerminate(t.Context(), pid)
	if err != nil || ok {
		t.Fatal("completed session must report not found", ok, err)
	}
}

func TestEvictedIDCannotAliasReusedPID(t *testing.T) {
	s := NewSessions()
	defer s.Close(context.Background())
	// Two records have identical OS identity. The session index must not use it.
	a, b := &Process{pid: 42}, &Process{pid: 42}
	old := s.registerLocked(a)
	delete(s.byID, old)
	fresh := s.registerLocked(b)
	if old == fresh || s.byID[old] != nil || s.byID[fresh] != b {
		t.Fatal("stale session alias")
	}
}

func TestKillByOSPIDUsesSessionTree(t *testing.T) {
	s := NewSessions()
	defer s.Close(context.Background())
	p, err := s.Launch(t.Context(), ShellOptions{Shell: "/bin/sh", Dir: t.TempDir(), Env: []string{"PATH=/usr/bin:/bin"}, Command: "printf '>>> '; read line"}, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.TerminateByOSPID(t.Context(), p.OSPID); !ok || err != nil {
		t.Fatal(ok, err)
	}
}
