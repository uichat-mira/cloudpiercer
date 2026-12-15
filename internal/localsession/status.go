package localsession

import (
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

// Phase describes the local handoff, not OS liveness.
type Phase uint8

const (
	Reserved Phase = iota + 1 // no endpoints accepted yet
	Attached                  // no exit or stop request observed
	Stopping                  // release requested, exit unconfirmed
	Draining                  // reaped, still collecting output or closing
	Finished                  // Wait can return the final result and any errors
)

// Status is a point-in-time observation. Elapsed covers attachment to the
// reported exit, excluding reservation and final cleanup. Prompt is a text
// hint only. It never changes the phase or implies input can be sent.
type Status struct {
	Phase   Phase
	Elapsed time.Duration
	Prompt  string
}

// Status looks up one issued handle. Closing revokes observation, while
// Wait remains available to reconcile cleanup for the original owner.
func (o *Owner) Status(h Handle) (Status, error) {
	if !o.owns(h) {
		return Status{}, ErrHandle
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closing {
		return Status{}, outputlog.ErrClosed
	}
	b, ok := o.active[h.entry]
	switch {
	case !ok:
		return Status{Phase: Finished, Elapsed: h.entry.elapsed}, nil
	case b == nil:
		return Status{Phase: Reserved}, nil
	case b.exit != nil:
		return Status{Phase: Draining, Elapsed: h.entry.elapsed}, nil
	default:
		return b.status(time.Now()), nil
	}
}

// Active snapshots only this owner's attached handles without a confirmed
// exit. It never queries the host. Callers own the returned map.
func (o *Owner) Active() (map[Handle]Status, error) {
	if !o.valid() {
		return nil, ErrHandle
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closing {
		return nil, outputlog.ErrClosed
	}
	now := time.Now()
	out := make(map[Handle]Status, len(o.active))
	for e, b := range o.active {
		if b != nil && b.exit == nil {
			out[Handle{e}] = b.status(now)
		}
	}
	return out, nil
}

func (b *binding) status(now time.Time) Status {
	s := Status{Phase: Attached, Elapsed: now.Sub(b.attached)}
	if b.request != nil {
		s.Phase = Stopping
	} else {
		if source, ok := b.output.(interface{ PublishedPrompt() string }); ok {
			s.Prompt = source.PublishedPrompt()
		} else if source, ok := b.output.(interface{ Prompt() string }); ok {
			s.Prompt = source.Prompt()
		} else {
			s.Prompt = b.tail.prompt()
		}
	}
	return s
}
