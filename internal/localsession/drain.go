package localsession

import (
	"errors"
	"io"
	"time"
	"unicode/utf8"

	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

// A stream read may end in the middle of a UTF-8 code point. Retain only the
// unfinished suffix, and publish open lines without waiting for LF.
func (o *scope) drain(e *entry, b *binding) error {
	buf := make([]byte, outputlog.MaxChunkBytes)
	pending, empty := 0, 0
	for {
		n, err := b.output.Read(buf[pending:])
		if n < 0 || n > len(buf)-pending {
			return errors.New("invalid local output read count")
		}
		if n == 0 && err == nil {
			// A transient empty read is legal. Bound a broken reader's spin.
			empty++
			if empty >= 100 {
				return io.ErrNoProgress
			}
			continue
		}
		empty = 0
		end := pending + n
		cut := end
		for i := end - 1; i >= 0 && end-i < utf8.UTFMax; i-- {
			if utf8.RuneStart(buf[i]) {
				if !utf8.FullRune(buf[i:end]) {
					cut = i
				}
				break
			}
		}
		if cut > 0 {
			if appendErr := o.publish(e, b, string(buf[:cut])); appendErr != nil {
				return appendErr
			}
		}
		pending = copy(buf, buf[cut:end])
		if err == io.EOF {
			if pending != 0 {
				return outputlog.ErrInvalidText
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Publish the output and its text hint in one owner transition. Once revoked,
// continue draining until EOF or the bounded interrupt without retaining text.
func (o *scope) publish(e *entry, b *binding, text string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closing {
		return nil
	}
	if err := e.record.Append(text); err != nil {
		if b.recorded && errors.Is(err, outputlog.ErrClosed) {
			return nil
		}
		return err
	}
	if source, ok := b.output.(interface{ Published(int) }); ok {
		source.Published(len(text))
	}
	if b.exit == nil && b.request == nil {
		if _, separate := b.output.(interface{ Prompt() string }); !separate {
			b.tail.append(text)
		}
	}
	return nil
}

func (o *scope) capture(e *entry, b *binding) {
	err := o.drain(e, b)
	o.mu.Lock()
	defer o.mu.Unlock()
	b.readDone = true
	if err != nil {
		b.err = errors.Join(b.err, err)
		if b.exit == nil && b.request == nil {
			b.request = err
			o.shutdown(e, b)
		}
	}
	o.closeOutput(e, b)
	o.reconcile(e, b)
}

// All helpers below enter with the scope lock held. Neither I/O nor external
// Close calls run under it. Pending cleanup continues to occupy its own slot.
func (o *scope) shutdown(e *entry, b *binding) {
	// The native shell's exit is distinct from EOF. Its ordinary
	// completion preserves late inherited-pipe output; explicit stops
	// and owner revocation still have bounded cleanup.
	_, native := b.lifetime.(retryableTermination)
	if b.timer == nil && (!native || b.request != nil || o.closing) {
		b.timer = time.AfterFunc(DrainGrace, func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			if !b.readDone {
				b.err = errors.Join(b.err, ErrDrain)
				o.closeOutput(e, b)
			}
		})
	}
	if b.shutdownStarted {
		return
	}
	b.shutdownStarted = true
	b.tail = streamTail{}
	go func() {
		err := b.lifetime.Close()
		o.mu.Lock()
		defer o.mu.Unlock()
		b.lifetimeClosed = true
		b.err = errors.Join(b.err, err)
		o.reconcile(e, b)
	}()
}

func (o *scope) closeOutput(e *entry, b *binding) {
	if b.closingOutput {
		return
	}
	b.closingOutput = true
	go func() {
		err := b.output.Close()
		o.mu.Lock()
		defer o.mu.Unlock()
		b.outputClosed = true
		b.err = errors.Join(b.err, err)
		o.reconcile(e, b)
	}()
}

func (o *scope) reconcile(e *entry, b *binding) {
	if b.attempt != nil || b.exit == nil || !b.readDone || !b.outputClosed || !b.lifetimeClosed {
		return
	}
	if b.timer != nil {
		b.timer.Stop()
	}
	e.result = Result{Reaped: true, CodeKnown: b.exit.Err == nil && b.exit.Signal == "", Signal: b.exit.Signal}
	if e.result.CodeKnown {
		e.result.Code = b.exit.Code
	}
	if b.exit.Stopped {
		e.result.Cause = b.request
	}
	e.err = errors.Join(b.err, b.exit.Err)
	if b.exit.Err != nil {
		e.record.Close()
	} else if !o.closing && !b.recorded {
		e.err = errors.Join(e.err, e.record.RecordTermination(b.at, b.exit.Code, b.exit.Signal))
	}
	o.finish(e)
}

func (o *scope) finish(e *entry) {
	delete(o.active, e)
	close(e.done)
	if o.closing {
		o.err = errors.Join(o.err, e.err)
		if len(o.active) == 0 {
			close(o.done)
		}
	}
}
