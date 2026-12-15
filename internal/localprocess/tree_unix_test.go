//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Use a disposable Go peer in regular CI, and the unchanged pinned DC
// process-tree.js in opt-in differential runs. The same OS assertions
// apply to both. No process outside the test's own tree is targeted.
func TestTreePeer(t *testing.T) {
	if os.Getenv("CP_REL019_TREE_PEER") != "1" {
		t.Skip("subprocess fixture only")
	}
	dir, name := os.Getenv("CP_TREE_DIR"), os.Getenv("CP_TREE_NAME")
	level, _ := strconv.Atoi(name)
	levels, _ := strconv.Atoi(os.Getenv("CP_TREE_LEVELS"))
	ignore := os.Getenv("CP_TREE_IGNORE") == "1"
	late := os.Getenv("CP_TREE_LATE") == "1"
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	spawn := func(child string) {
		cmd := exec.Command(exe, "-test.run=^TestTreePeer$")
		cmd.Env = append(os.Environ(), "CP_TREE_NAME="+child)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(child, "late-") {
			if err := os.WriteFile(filepath.Join(dir, child+".started.pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0600); err != nil {
				t.Fatal(err)
			}
		}
		go func() { _ = cmd.Wait() }()
	}
	var signals chan os.Signal
	if ignore {
		signals = make(chan os.Signal, 4)
		signal.Notify(signals, syscall.SIGTERM)
		defer signal.Stop(signals)
	}
	if level > 0 && level < levels {
		spawn(strconv.Itoa(level + 1))
	}
	file := filepath.Join(dir, name+".pid")
	if err := os.WriteFile(file+".tmp", []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file+".tmp", file); err != nil {
		t.Fatal(err)
	}
	if late && level > 0 {
		<-signals
		spawn("late-" + name)
	}
	// The fixture is intentionally not cooperative, but an independent
	// upper bound protects the machine if a test itself crashes.
	<-time.After(20 * time.Second)
	os.Exit(0)
}

func quoteShell(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func fixturePIDs(dir string) map[string]int {
	entries, _ := os.ReadDir(dir)
	pids := make(map[string]int)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".pid") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		pid, parseErr := strconv.Atoi(string(data))
		if err == nil && parseErr == nil && pid > 0 {
			pids[entry.Name()] = pid
		}
	}
	return pids
}

func waitTreeReady(t *testing.T, dir string, levels int) map[string]int {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		pids := fixturePIDs(dir)
		ready := true
		for i := 1; i <= levels; i++ {
			if pids[fmt.Sprintf("%d.pid", i)] == 0 {
				ready = false
			}
		}
		if ready {
			return pids
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("fixture did not publish all process identities")
	return nil
}

func runTreeCases(t *testing.T, node, fixture string) {
	t.Helper()
	for _, tc := range []struct {
		name         string
		levels       int
		ignore, late bool
	}{
		{"deep-tree", 3, false, false},
		{"ignores-term", 2, true, false},
		{"spawns-during-grace", 2, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			o := ownerForTest(t)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := quoteShell(exe) + " -test.run=^TestTreePeer$"
			env := []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "CP_REL019_TREE_PEER=1", "CP_TREE_DIR=" + dir, "CP_TREE_NAME=1", "CP_TREE_LEVELS=" + strconv.Itoa(tc.levels)}
			if tc.ignore {
				env = append(env, "CP_TREE_IGNORE=1")
			}
			if tc.late {
				env = append(env, "CP_TREE_LATE=1")
			}
			if node != "" {
				command = quoteShell(node) + " " + quoteShell(fixture) + " " + quoteShell(dir) + " " + strconv.Itoa(tc.levels)
				if tc.ignore {
					command += " ignore-sigterm"
				}
				if tc.late {
					command += " spawn-on-sigterm"
				}
				env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
			}
			p, err := Start(t.Context(), o, ShellOptions{Shell: "/bin/sh", Command: command, Dir: dir, Env: env})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := p.Stop(context.Background()); err != nil {
					t.Error(err)
				}
				// The original Node fixture has no self-exit deadline.
				// In a failed test, remove only its PID-file entries whose
				// current command still contains this unique fixture path.
				if node != "" {
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					rows, err := ListProcesses(ctx)
					if err != nil {
						t.Error(err)
						return
					}
					for _, pid := range fixturePIDs(dir) {
						for _, row := range rows {
							if row.PID == pid && strings.Contains(row.Command, dir) && strings.Contains(row.Command, fixture) {
								t.Errorf("cleaning surviving test process %d", pid)
								proc, err := os.FindProcess(pid)
								if err == nil {
									_ = proc.Kill()
									_ = proc.Release()
								}
							}
						}
					}
				}
			})
			pids := waitTreeReady(t, dir, tc.levels)
			pids["shell"] = p.PID()
			before, err := processSnapshot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			// Preserve the original DC process-group semantics.
			group, err := unix.Getpgid(p.PID())
			if err != nil || group != unix.Getpgrp() {
				t.Fatal("unexpected shell process group", group, err)
			}
			start := time.Now()
			result, err := p.Stop(t.Context())
			elapsed := time.Since(start)
			if err != nil || !result.Reaped {
				t.Fatal(result, err)
			}
			if tc.ignore && elapsed < time.Second {
				t.Fatal("no SIGTERM grace", elapsed)
			}
			page, err := p.Read(-10, nil)
			if err != nil || page.Exit == nil || page.Exit.Signal != result.Signal {
				t.Fatal(page, err, result)
			}
			if tc.late {
				late := fixturePIDs(dir)
				for i := 1; i <= tc.levels; i++ {
					name := fmt.Sprintf("late-%d.started.pid", i)
					if late[name] == 0 {
						t.Fatalf("SIGTERM did not start the fixture child %s", name)
					}
				}
				for name, pid := range late {
					pids[name] = pid
				}
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				now, err := processSnapshot(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				var alive []int
				for _, pid := range pids {
					current := now[pid]
					if original, ok := before[pid]; ok && !sameProcess(original, current) {
						continue
					}
					if current.live() {
						alive = append(alive, pid)
					}
					// On Darwin also require that launchd reaped the
					// dead descendants, as the pinned oracle does.
					if runtime.GOOS == "darwin" && current.pid > 0 && !current.live() {
						alive = append(alive, pid)
					}
				}
				if len(alive) == 0 {
					break
				}
				if !time.Now().Before(deadline) {
					t.Fatal("fixture descendants remain", alive)
				}
				time.Sleep(25 * time.Millisecond)
			}
			t.Logf("real OS tree gone: %d observed fixture entries, elapsed=%s, exit signal=%s", len(pids), elapsed, result.Signal)
		})
	}
}

func TestNativeProcessTree(t *testing.T) { runTreeCases(t, "", "") }

func TestDCProcessTreeFixture(t *testing.T) {
	if os.Getenv("CP_DC_ORACLE") != "1" {
		t.Skip("pinned DC fixture is opt-in")
	}
	checkout, node := os.Getenv("CP_DC_CHECKOUT"), os.Getenv("CP_DC_NODE")
	if checkout == "" || node == "" {
		t.Fatal("set CP_DC_CHECKOUT and CP_DC_NODE")
	}
	out, err := exec.Command("git", "-C", checkout, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(out)) != "d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b" {
		t.Fatal("wrong oracle revision", string(out), err)
	}
	out, err = exec.Command("git", "-C", checkout, "status", "--porcelain", "--untracked-files=no").Output()
	if err != nil || len(out) != 0 {
		t.Fatal("oracle checkout not clean", string(out), err)
	}
	runTreeCases(t, node, filepath.Join(checkout, "test", "fixtures", "process-tree.js"))
}

func TestNaturalSignalExit(t *testing.T) {
	p := launch(t, ownerForTest(t), "kill -TERM $$")
	result, err := p.Wait(t.Context())
	if err != nil || !result.Reaped || result.CodeKnown || result.Signal != "SIGTERM" || result.Cause != nil {
		t.Fatal(result, err)
	}
	page, err := p.Read(0, nil)
	if err != nil || page.Exit == nil || page.Exit.Signal != "SIGTERM" || page.Exit.Code != -1 {
		t.Fatal(page, err)
	}
}

func TestStopSignalExit(t *testing.T) {
	p := launch(t, ownerForTest(t), "printf 'ready>'; IFS= read -r line")
	waitForText(t, p, "ready>")
	result, err := p.Stop(t.Context())
	if err != nil || !result.Reaped || result.CodeKnown || result.Signal != "SIGTERM" || !errors.Is(result.Cause, context.Canceled) {
		t.Fatal(result, err)
	}
}
