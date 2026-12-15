//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"strings"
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
	mark, err := p.cursor.Snapshot()
	if err != nil {
		return Interaction{}, err
	}
	streams := p.output.hints.Mark()
	atPrompt := p.output.Prompt() != ""
	if err := p.Send(ctx, input); err != nil {
		return Interaction{}, err
	}
	if !waitForPrompt {
		return Interaction{Status: localsession.Status{Phase: localsession.Attached}}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, outputlog.MaxWait)
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	var out strings.Builder
	next := mark
	for {
		select {
		case <-tick.C:
		case <-ctx.Done():
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return Interaction{}, ctx.Err()
			}
		}
		chunk, end, err := p.cursor.Since(next)
		if err != nil {
			return Interaction{}, err
		}
		next = end
		out.WriteString(chunk)
		// Preserve the existing record's bound; the exact upstream larger
		// retention limit is a separate REL-019 buffer parity task.
		if out.Len() > outputlog.MaxRetainedBytes {
			text := out.String()
			start := len(text) - outputlog.MaxRetainedBytes
			for start < len(text) && text[start]&0xc0 == 0x80 {
				start++
			}
			out.Reset()
			out.WriteString(text[start:])
		}
		status, err := p.Status()
		if err != nil {
			return Interaction{}, err
		}
		// An old prompt before input cannot complete a new interaction.
		if status.Phase == localsession.Attached {
			status.Prompt = p.output.hints.PromptSince(streams)
		}
		timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
		if status.Phase == localsession.Finished || status.Phase == localsession.Draining || (out.Len() > 0 && status.Prompt != "") || timedOut {
			return Interaction{
				Output: localsession.CleanProcessOutput(out.String(), input, atPrompt),
				Status: status, TimedOut: timedOut && status.Prompt == "" && status.Phase == localsession.Attached,
			}, nil
		}
	}
}
