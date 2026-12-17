//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// DC v0.3.5 src/utils/process-tree.ts uses ps parent snapshots, SIGTERM,
// a one-second grace, a second tree walk and SIGKILL. Keep the existing
// Unix process group: changing it changes foreground terminal semantics.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
type processInfo struct {
	pid, parent  int
	start, state string
}

func processSnapshot(ctx context.Context) (map[int]processInfo, error) {
	cmd := exec.CommandContext(ctx, "/bin/ps", "-A", "-o", "pid=,ppid=,lstart=,stat=")
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	result := make(map[int]processInfo)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 8 {
			return nil, fmt.Errorf("unexpected ps process record")
		}
		pid, e1 := strconv.Atoi(fields[0])
		parent, e2 := strconv.Atoi(fields[1])
		if e1 != nil || e2 != nil {
			return nil, errors.New("invalid process identity")
		}
		result[pid] = processInfo{pid: pid, parent: parent, start: strings.Join(fields[2:7], " "), state: fields[7]}
	}
	return result, nil
}

func sameProcess(a, b processInfo) bool {
	return a.pid > 0 && a.pid == b.pid && a.start == b.start
}

func (p processInfo) live() bool {
	return p.pid > 0 && !strings.HasPrefix(p.state, "Z")
}

// Find descendants of any previously observed identity that still exists.
// In particular, an already reaped parent is not replaced by a reused PID.
func extendTree(known map[int]processInfo, snapshot map[int]processInfo) {
	children := make(map[int][]processInfo)
	for _, p := range snapshot {
		children[p.parent] = append(children[p.parent], p)
	}
	var queue []processInfo
	for pid, p := range known {
		if current := snapshot[pid]; sameProcess(p, current) {
			queue = append(queue, current)
		}
	}
	seen := make(map[int]bool)
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if seen[p.pid] {
			continue
		}
		seen[p.pid] = true
		for _, child := range children[p.pid] {
			if previous, ok := known[child.pid]; ok && !sameProcess(previous, child) {
				continue
			}
			known[child.pid] = child
			queue = append(queue, child)
		}
	}
}

func signalTree(root *os.Process, known, snapshot map[int]processInfo, sig syscall.Signal) (bool, error) {
	var rootSignaled bool
	var failure error
	for pid, identity := range known {
		if p := snapshot[pid]; !sameProcess(identity, p) || !p.live() {
			continue
		}
		if pid == root.Pid {
			err := root.Signal(sig)
			if err == nil {
				rootSignaled = true
			} else if !errors.Is(err, os.ErrProcessDone) {
				failure = errors.Join(failure, err)
			}
			continue
		}
		// Linux's os.FindProcess uses a pidfd where available; on Darwin
		// the ps identity check is best-effort, as in the upstream tree walk.
		proc, err := os.FindProcess(pid)
		if err == nil {
			err = proc.Signal(sig)
			proc.Release()
		}
		if err != nil && !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH) {
			failure = errors.Join(failure, fmt.Errorf("signal descendant %d: %w", pid, err))
		}
	}
	return rootSignaled, failure
}

// Termination only starts at the shell handle created by Start. No public
// arbitrary-PID control, process group broadcast, or command policy.
func terminateTree(root *os.Process) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := root.Signal(syscall.Signal(0)); err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			return false, nil
		}
		return false, err
	}
	snapshot, err := processSnapshot(ctx)
	if err != nil {
		// Like DC, attempt to release the directly owned root on a failed
		// walk, but do not claim that the tree was terminated.
		killErr := root.Kill()
		return killErr == nil, errors.Join(err, killErr)
	}
	if err := root.Signal(syscall.Signal(0)); err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			return false, nil
		}
		return false, err
	}
	initial := snapshot[root.Pid]
	if !initial.live() {
		return false, nil
	}
	known := map[int]processInfo{root.Pid: initial}
	extendTree(known, snapshot)
	stopped, failure := signalTree(root, known, snapshot, syscall.SIGTERM)
	grace := time.Now().Add(time.Second)
	for {
		snapshot, err = processSnapshot(ctx)
		if err != nil {
			return stopped, errors.Join(failure, err)
		}
		extendTree(known, snapshot)
		live := false
		for pid, identity := range known {
			if p := snapshot[pid]; sameProcess(identity, p) && p.live() {
				live = true
				break
			}
		}
		if !live {
			return stopped, failure
		}
		if !time.Now().Before(grace) {
			break
		}
		select {
		case <-ctx.Done():
			return stopped, errors.Join(failure, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	signaled, err := signalTree(root, known, snapshot, syscall.SIGKILL)
	stopped = stopped || signaled
	failure = errors.Join(failure, err)
	for {
		snapshot, err = processSnapshot(ctx)
		if err != nil {
			return stopped, errors.Join(failure, err)
		}
		live := false
		for pid, identity := range known {
			if p := snapshot[pid]; sameProcess(identity, p) && p.live() {
				live = true
				break
			}
		}
		if !live {
			return stopped, failure
		}
		select {
		case <-ctx.Done():
			return stopped, errors.Join(failure, errors.New("some descendants may still be running"), ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// TerminatePID follows DC terminatePid for a process outside the session table.
func TerminatePID(ctx context.Context, pid int) error {
	if pid <= 0 {
		return syscall.EINVAL
	}
	initial, err := processSnapshot(ctx)
	if err != nil {
		return err
	}
	target := initial[pid]
	if !target.live() {
		return syscall.ESRCH
	}
	for _, step := range []struct {
		signal syscall.Signal
		wait   time.Duration
	}{{syscall.SIGTERM, time.Second}, {syscall.SIGKILL, 2 * time.Second}} {
		if err := syscall.Kill(pid, step.signal); err != nil {
			if step.signal == syscall.SIGKILL && errors.Is(err, syscall.ESRCH) {
				return nil
			}
			return err
		}
		until := time.Now().Add(step.wait)
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
			snapshot, err := processSnapshot(ctx)
			if err != nil {
				return err
			}
			current := snapshot[pid]
			if !sameProcess(target, current) || !current.live() {
				return nil
			}
			if time.Now().After(until) {
				break
			}
		}
	}
	return fmt.Errorf("PID %d still runs after termination", pid)
}
