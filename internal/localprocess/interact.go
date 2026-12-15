//go:build windows || darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

type Interaction struct {
	Output   string
	Status   localsession.Status
	TimedOut bool
}

// Interact uses the existing retained timeline and per-stream marks.
// A response wait never advances the ordinary read_process_output cursor.
// The caller selects its timeout through ctx; the frozen ceiling is 50s.
func (p *Process) Interact(ctx context.Context, input string, waitForPrompt bool) (Interaction, error) {
	return p.interact(ctx, input, waitForPrompt, outputlog.MaxWait)
}

func (p *Process) interact(ctx context.Context, input string, waitForPrompt bool, timeout time.Duration) (Interaction, error) {
	mark, err := p.cursor.Snapshot()
	if err != nil {
		return Interaction{}, err
	}
	streams := p.output.hints.Mark()
	atPrompt := p.output.PublishedPrompt() != ""
	if err := p.Send(ctx, input); err != nil {
		return Interaction{}, err
	}
	if !waitForPrompt {
		return Interaction{Status: localsession.Status{Phase: localsession.Attached}}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, min(timeout, outputlog.MaxWait))
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	var response outputlog.TextTail
	next := mark
	for {
		select {
		case <-tick.C:
		case <-ctx.Done():
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return Interaction{}, ctx.Err()
			}
		}
		status, err := p.Status()
		if err != nil {
			return Interaction{}, err
		}
		// An old prompt before input cannot complete a new interaction.
		if status.Phase == localsession.Attached {
			status.Prompt = p.output.PublishedPromptSince(streams)
		}
		chunk, end, err := p.cursor.Since(next)
		if err != nil {
			return Interaction{}, err
		}
		next = end
		response.Append(chunk, outputlog.MaxRetainedUnits, outputlog.MaxRetainedUnits)

		timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
		if status.Phase == localsession.Finished || status.Phase == localsession.Draining || (end > mark && status.Prompt != "") || timedOut {
			return Interaction{
				Output: localsession.CleanProcessOutput(response.String(), input, atPrompt),
				Status: status, TimedOut: timedOut && status.Prompt == "" && status.Phase == localsession.Attached,
			}, nil
		}
	}
}
