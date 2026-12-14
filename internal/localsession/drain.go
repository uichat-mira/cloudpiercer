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
func drain(record *outputlog.Record, src io.Reader) error {
	buf := make([]byte, outputlog.MaxChunkBytes)
	pending := 0
	for {
		n, err := src.Read(buf[pending:])
		if n == 0 && err == nil {
			return io.ErrNoProgress
		}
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
		if cut > 0 && record != nil {
			if appendErr := record.Append(string(buf[:cut])); appendErr == outputlog.ErrClosed {
				// Owner shutdown revokes readers immediately, but still drain
				// the terminal until EOF or the bounded close interrupts it.
				record = nil
			} else if appendErr != nil {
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

func (o *scope) capture(e *entry, b *binding) {
	err := drain(e.record, b.output)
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
	if b.timer != nil {
		return
	}
	b.timer = time.AfterFunc(DrainGrace, func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		if !b.readDone {
			b.err = errors.Join(b.err, ErrDrain)
			o.closeOutput(e, b)
		}
	})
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
	if b.exit == nil || !b.readDone || !b.outputClosed || !b.lifetimeClosed {
		return
	}
	b.timer.Stop()
	e.result = Result{Reaped: true, Code: b.exit.Code}
	if b.exit.Stopped {
		e.result.Cause = b.request
	}
	e.err = errors.Join(b.err, b.exit.Err)
	if b.exit.Err != nil {
		e.record.Close()
	} else if !o.closing {
		e.err = errors.Join(e.err, e.record.RecordExit(b.at, b.exit.Code))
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
