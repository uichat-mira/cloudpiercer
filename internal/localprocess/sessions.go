//go:build windows || darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

// Sessions binds terminal IDs to the existing owner's handles. It is owned
// by the trusted host; the Device grant and consumer ownership stay outside.
// The record collection alone decides when completed output is evicted.
type Sessions struct {
	mu     sync.Mutex
	owner  *localsession.Owner
	byID   map[int]*Process
	nextID int
}

var ErrNoSession = errors.New("no session found")

// Device session IDs never alias an OS PID or another session within
// this provider generation. Clients pass them in the existing pid field.
func NewSessions() *Sessions {
	return &Sessions{owner: localsession.New(), byID: make(map[int]*Process), nextID: 1 << 32}
}

// RetainedIDs includes finished sessions whose output is still available.
func (s *Sessions) RetainedIDs() map[int]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	ids := make(map[int]bool, len(s.byID))
	for id := range s.byID {
		ids[id] = true
	}
	return ids
}

func (s *Sessions) pruneLocked() {
	for pid, p := range s.byID {
		if _, err := p.cursor.Snapshot(); errors.Is(err, outputlog.ErrClosed) {
			delete(s.byID, pid)
		}
	}
}

type Started struct {
	PID           int
	OSPID         int
	Shell, Output string
	Status        localsession.Status
	WaitCapped    bool
}

// Launch creates the process once and waits only for initial output, a
// prompt, completion or the fixed observation ceiling. A timeout is not
// termination. If the call is cancelled after launch, the process stays
// owned by this set for later cleanup; callers must not replay unknown starts.
func (s *Sessions) Launch(ctx context.Context, opt ShellOptions, timeout time.Duration) (Started, error) {
	p, err := Start(ctx, s.owner, opt)
	if err != nil {
		return Started{}, err
	}
	s.mu.Lock()
	s.pruneLocked()
	if s.byID == nil {
		s.mu.Unlock()
		_, stopErr := p.Stop(context.Background())
		return Started{}, errors.Join(outputlog.ErrClosed, stopErr)
	}
	s.registerLocked(p)
	s.mu.Unlock()
	return p.initial(ctx, timeout, outputlog.MaxWait)
}

// Called once per launch, before the cancellable initial observation.
func (s *Sessions) registerLocked(p *Process) int {
	p.sessionID = s.nextID
	s.nextID++
	s.byID[p.sessionID] = p
	return p.sessionID
}

func (p *Process) initial(ctx context.Context, timeout, ceiling time.Duration) (Started, error) {
	started := Started{PID: p.sessionID, OSPID: p.PID(), Shell: p.Shell()}
	wait, cancel := context.WithTimeout(ctx, min(timeout, ceiling))
	defer cancel()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	var response outputlog.TextTail
	var next uint64
	for {
		status, err := p.Status()
		if err != nil {
			return started, err
		}
		chunk, end, err := p.cursor.Since(next)
		if err != nil {
			return started, err
		}
		next = end
		// DC wait-phase output resets to a 1 Mi-unit tail whenever
		// it grows beyond 2 Mi units. The history cap is independent.
		response.Append(chunk, 2<<20, 1<<20)
		if status.Phase == localsession.Finished || status.Phase == localsession.Draining || status.Prompt != "" || wait.Err() != nil {
			if ctx.Err() != nil {
				return started, ctx.Err()
			}
			started.Output = response.String()
			started.Status = status
			started.WaitCapped = wait.Err() != nil && timeout > ceiling && status.Prompt == "" && status.Phase == localsession.Attached
			return started, nil
		}
		select {
		case <-tick.C:
		case <-wait.Done():
		}
	}
}

func (s *Sessions) Get(pid int) (*Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	if p := s.byID[pid]; p != nil {
		return p, nil
	}
	return nil, ErrNoSession
}

// ReadOutput implements an observation timeout, not a failed tool call.
func (s *Sessions) ReadOutput(ctx context.Context, pid, offset int, length *int, timeout time.Duration) (outputlog.Page, error) {
	p, err := s.Get(pid)
	if err != nil {
		return outputlog.Page{}, err
	}
	if err := ctx.Err(); err != nil {
		return outputlog.Page{}, err
	}
	if offset != 0 || timeout <= 0 {
		return p.Read(offset, length)
	}
	wait, cancel := context.WithTimeout(ctx, min(timeout, outputlog.MaxWait))
	defer cancel()
	page, err := p.ReadNext(wait, length)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return p.Read(offset, length)
	}
	return page, err
}

type InteractionReply struct {
	Interaction
	ShownLines, TotalLines int
	Truncated, WaitCapped  bool
}

// Interact applies the DC response line limit without truncating history.
func (s *Sessions) Interact(ctx context.Context, pid int, input string, waitForPrompt bool, timeout time.Duration, maxLines int) (InteractionReply, error) {
	p, err := s.Get(pid)
	if err != nil {
		return InteractionReply{}, err
	}
	if maxLines < 0 {
		return InteractionReply{}, outputlog.ErrInvalidLength
	}
	r, err := p.interact(ctx, input, waitForPrompt, timeout)
	if ctx.Err() != nil {
		return InteractionReply{}, ctx.Err()
	}
	if err != nil {
		return InteractionReply{}, err
	}
	out := InteractionReply{Interaction: r, WaitCapped: r.TimedOut && timeout > outputlog.MaxWait}
	if strings.TrimSpace(r.Output) != "" {
		out.TotalLines = strings.Count(r.Output, "\n") + 1
	}
	out.ShownLines = min(out.TotalLines, maxLines)
	out.Truncated = out.TotalLines > out.ShownLines
	if out.Truncated {
		if maxLines == 0 {
			out.Output = ""
		} else {
			at := 0
			for range maxLines {
				at += strings.IndexByte(out.Output[at:], '\n') + 1
			}
			out.Output = out.Output[:at-1]
		}
	}
	return out, nil
}

// ForceTerminate reports not-found for a completed or unknown session.
// TerminateByOSPID preserves kill_process tree cleanup for native shells.
// Retained output may include older sessions with a recycled OS PID.
func (s *Sessions) TerminateByOSPID(ctx context.Context, pid int) (bool, error) {
	s.mu.Lock()
	var latest int
	for id, p := range s.byID {
		if p.PID() == pid && id > latest {
			latest = id
		}
	}
	s.mu.Unlock()
	if latest == 0 {
		return false, nil
	}
	return s.ForceTerminate(ctx, latest)
}

func (s *Sessions) ForceTerminate(ctx context.Context, pid int) (bool, error) {
	p, err := s.Get(pid)
	if errors.Is(err, ErrNoSession) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	status, err := p.Status()
	if err != nil {
		return false, err
	}
	if status.Phase == localsession.Draining || status.Phase == localsession.Finished {
		return false, nil
	}
	result, err := p.Stop(ctx)
	return result.Reaped && err == nil, err
}

type SessionInfo struct {
	PID    int
	Status localsession.Status
}

func (s *Sessions) List() ([]SessionInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID == nil {
		return nil, outputlog.ErrClosed
	}
	s.pruneLocked()
	active, err := s.owner.Active()
	if err != nil {
		return nil, err
	}
	out := make([]SessionInfo, 0, len(active))
	for pid, p := range s.byID {
		if status, ok := active[p.handle]; ok {
			out = append(out, SessionInfo{PID: pid, Status: status})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out, nil
}

func (s *Sessions) Close(ctx context.Context) error {
	s.mu.Lock()
	s.byID = nil
	s.mu.Unlock()
	return s.owner.Close(ctx)
}
