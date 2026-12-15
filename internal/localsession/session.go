// Package localsession coordinates already-owned local output and lifetime
// endpoints. It cannot launch a worker, send it input, or look one up by ID.
//
// Exit retention and shared stop semantics reference Desktop Commander v0.3.5
// src/terminal-manager.ts (d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b).
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package localsession

import (
	"context"
	"errors"
	"io"
	"reflect"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/outputlog"
)

const (
	DrainGrace    = 2 * time.Second
	ShutdownLimit = 4 * time.Second
)

var (
	ErrHandle = errors.New("invalid local session handle")
	ErrState  = errors.New("invalid local session transition")
	ErrDrain  = errors.New("output did not finish before the drain deadline")
)

// A non-zero-size identity prevents a stale handle retaining the whole owner.
type identity struct{ marker byte }

// Handle is an opaque reference scoped to the Owner that reserved it.
type Handle struct{ entry *entry }

// Owner is one local ownership generation. Use New and keep the original
// pointer. The host must validate ownership before handing off endpoints.
type Owner struct{ *scope }

type scope struct {
	mu      sync.Mutex
	owner   *Owner
	key     *identity
	logs    *outputlog.Collection
	active  map[*entry]*binding
	closing bool
	done    chan struct{}
	err     error
}

type entry struct {
	key     *identity
	record  *outputlog.Record
	done    chan struct{}
	result  Result
	elapsed time.Duration
	err     error
}

// Exit must come from the existing worker's sole waiter after reaping.
// Stopped is an explicit acknowledgement, never inferred from a numeric code.
// If the exit status was unavailable, Err prevents a fabricated output exit.
type Exit struct {
	Code    int
	Signal  string
	Stopped bool
	Err     error
}

// Result is final only after all endpoint cleanup and worker reconciliation.
// CodeKnown distinguishes a numeric exit code from a signal or failed observation.
// Cause is set only for an acknowledged stop or an unused reservation.
type Result struct {
	Reaped    bool
	CodeKnown bool
	Code      int
	Signal    string
	Cause     error
}

// Native process endpoints can report a failed termination without giving
// up their input/output ownership. Legacy cooperative endpoints just Close.
type retryableTermination interface{ Terminate() error }
type stopAttempt struct {
	done chan struct{}
	err  error
}

type binding struct {
	output          io.ReadCloser
	lifetime        io.Closer
	attached        time.Time
	tail            streamTail
	exit            *Exit
	at              time.Time
	request         error
	attempt         *stopAttempt
	timer           *time.Timer
	readDone        bool
	shutdownStarted bool
	recorded        bool
	closingOutput   bool
	outputClosed    bool
	lifetimeClosed  bool
	err             error
}

func New() *Owner {
	o := &Owner{&scope{
		key: new(identity), logs: outputlog.NewCollection(time.Now),
		active: make(map[*entry]*binding), done: make(chan struct{}),
	}}
	o.owner = o
	return o
}

func (o *Owner) valid() bool {
	return o != nil && o.scope != nil && o.owner == o
}

func (o *Owner) owns(h Handle) bool {
	return o.valid() && h.entry != nil && h.entry.key == o.key
}

// Reserve creates a record before any resources are provisioned. Stop releases
// an unused reservation. No ownership transfers until Attach succeeds.
func (o *Owner) Reserve() (Handle, error) {
	if !o.valid() {
		return Handle{}, ErrHandle
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closing {
		return Handle{}, outputlog.ErrClosed
	}
	r, err := o.logs.Open()
	if err != nil {
		return Handle{}, err
	}
	e := &entry{key: o.key, record: r, done: make(chan struct{})}
	o.active[e] = nil
	return Handle{e}, nil
}

// Attach takes exclusive ownership of two distinct local pointer handles. Closing
// lifetime requests cooperative release. Closing output must unblock Read.
// The existing waiter is responsible for reporting the confirmed exit.
func (o *Owner) Attach(h Handle, output io.ReadCloser, lifetime io.Closer) error {
	if !o.owns(h) {
		return ErrHandle
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	e := h.entry
	if b, ok := o.active[e]; !ok || b != nil || o.closing {
		return ErrState
	}
	// Require stable endpoint identities. Do not release a rejected transfer.
	for _, endpoint := range []io.Closer{output, lifetime} {
		v := reflect.ValueOf(endpoint)
		if v.Kind() != reflect.Pointer || v.IsNil() {
			return ErrState
		}
		for _, live := range o.active {
			if live != nil && (endpoint == live.output || endpoint == live.lifetime) {
				return ErrState
			}
		}
	}
	if output == lifetime {
		return ErrState
	}
	b := &binding{output: output, lifetime: lifetime, attached: time.Now()}
	o.active[e] = b
	go o.capture(e, b)
	return nil
}

// Cursor returns an independent reader. Read and ReadNext enforce retention,
// even for a cursor obtained before an output record was evicted.
func (o *Owner) Cursor(h Handle) (*outputlog.Cursor, error) {
	if !o.owns(h) {
		return nil, ErrHandle
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closing {
		return nil, outputlog.ErrClosed
	}
	if b, ok := o.active[h.entry]; ok && b == nil {
		return nil, ErrState
	}
	return h.entry.record.Cursor(), nil
}

// Reaped accepts one terminal observation, including after Stop or Close timed
// out. A natural exit wins over a concurrent request that was not acknowledged.
func (o *Owner) Reaped(h Handle, exit Exit) error {
	if !o.owns(h) {
		return ErrHandle
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	e := h.entry
	b := o.active[e]
	if b == nil || b.exit != nil {
		return ErrState
	}
	b.exit, b.at = &exit, time.Now()
	e.elapsed = b.at.Sub(b.attached)
	if exit.Stopped && b.request == nil {
		b.err = errors.Join(b.err, ErrState)
	}
	// Like DC, an OS exit is visible immediately, independently of
	// EOF from pipes inherited by a child that outlived the shell.
	if _, native := b.lifetime.(retryableTermination); native && !o.closing && exit.Err == nil {
		err := e.record.RecordTermination(b.at, exit.Code, exit.Signal)
		b.recorded = err == nil
		b.err = errors.Join(b.err, err)
	}
	o.shutdown(e, b)
	o.reconcile(e, b)
	return nil
}

// Wait observes for at most outputlog.MaxWait. A deadline never cancels
// the worker or prevents a later observation.
func (o *Owner) Wait(ctx context.Context, h Handle) (Result, error) {
	if !o.owns(h) {
		return Result{}, ErrHandle
	}
	ctx, cancel := context.WithTimeout(ctx, outputlog.MaxWait)
	defer cancel()
	e := h.entry
	if err := await(ctx, e.done); err != nil {
		return Result{}, err
	}
	return e.result, e.err
}

// Stop coalesces competing requests. The first reason is retained. A deadline
// limits the caller's wait, never providing evidence of successful cleanup.
func (o *Owner) Stop(ctx context.Context, h Handle, reason error) (Result, error) {
	if !o.owns(h) {
		return Result{}, ErrHandle
	}
	if reason != context.Canceled && reason != context.DeadlineExceeded {
		return Result{}, ErrState
	}
	ctx, cancel := context.WithTimeout(ctx, ShutdownLimit)
	defer cancel()
	o.mu.Lock()
	e := h.entry
	b := o.active[e]
	var attempt *stopAttempt
	if b != nil && b.attempt != nil {
		attempt = b.attempt
	} else if b != nil && b.exit == nil && b.request == nil && !o.closing {
		if native, ok := b.lifetime.(retryableTermination); ok {
			b.request = reason
			attempt = &stopAttempt{done: make(chan struct{})}
			b.attempt = attempt
			go o.terminate(e, b, native, attempt)
		}
	}
	if attempt == nil {
		o.stop(e, reason)
	}
	o.mu.Unlock()
	if attempt != nil {
		if err := await(ctx, attempt.done); err != nil {
			return Result{}, err
		}
		if attempt.err != nil {
			return Result{}, attempt.err
		}
	}
	return o.Wait(ctx, h)
}

// Coalesce simultaneous native stops, but do not cache a failed attempt
// against a still-live session. Its owner and streams remain usable.
func (o *scope) terminate(e *entry, b *binding, native retryableTermination, a *stopAttempt) {
	err := native.Terminate()
	o.mu.Lock()
	defer o.mu.Unlock()
	a.err = err
	b.attempt = nil
	if err != nil && b.exit == nil && !o.closing && !b.readDone {
		b.request = nil
	} else {
		b.err = errors.Join(b.err, err)
		o.shutdown(e, b)
	}
	close(a.done)
	o.reconcile(e, b)
}

func (o *scope) stop(e *entry, reason error) {
	b, ok := o.active[e]
	if !ok {
		return
	}
	if b == nil {
		e.record.Close()
		e.result.Cause = reason
		o.finish(e)
		return
	}
	if o.closing && b.exit != nil {
		o.shutdown(e, b)
		return
	}
	if b.exit == nil && b.request == nil {
		b.request = reason
		o.shutdown(e, b)
	}
}

// Close revokes all readers and admission immediately, then joins the entire
// owner within one shared budget. A later Close can observe late completion.
func (o *Owner) Close(ctx context.Context) error {
	if !o.valid() {
		return ErrHandle
	}
	ctx, cancel := context.WithTimeout(ctx, ShutdownLimit)
	defer cancel()
	o.mu.Lock()
	if !o.closing {
		o.closing = true
		o.logs.Close()
		if len(o.active) == 0 {
			close(o.done)
		}
		for e := range o.active {
			o.stop(e, context.Canceled)
		}
	}
	o.mu.Unlock()
	if err := await(ctx, o.done); err != nil {
		return err
	}
	return o.err
}

func await(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		select {
		case <-done:
			return nil
		default:
			return ctx.Err()
		}
	}
}
