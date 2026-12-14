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
type Handle struct{ entry *entry }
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
	key    *identity
	record *outputlog.Record
	done   chan struct{}
	result Result
	err    error
}

// Exit must come from the existing worker's sole waiter after reaping.
// Stopped is an explicit acknowledgement, never inferred from a numeric code.
// If the exit status was unavailable, Err prevents a fabricated output exit.
type Exit struct {
	Code    int
	Stopped bool
	Err     error
}

// Result is final only after all endpoint cleanup and worker reconciliation.
// Cause is set only for an acknowledged stop or an unused reservation.
type Result struct {
	Reaped bool
	Code   int
	Cause  error
}

type binding struct {
	output         io.ReadCloser
	lifetime       io.Closer
	exit           *Exit
	at             time.Time
	request        error
	timer          *time.Timer
	readDone       bool
	closingOutput  bool
	outputClosed   bool
	lifetimeClosed bool
	err            error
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

// Reserve checks capacity before any resources are provisioned. Stop releases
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
	b := &binding{output: output, lifetime: lifetime}
	o.active[e] = b
	go o.capture(e, b)
	return nil
}

func (o *Owner) Cursor(h Handle) (*outputlog.Cursor, error) {
	if !o.owns(h) {
		return nil, ErrHandle
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closing {
		return nil, outputlog.ErrClosed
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
	if exit.Stopped && b.request == nil {
		b.err = errors.Join(b.err, ErrState)
	}
	o.shutdown(e, b)
	o.reconcile(e, b)
	return nil
}

// Wait observes only. A caller deadline does not cancel the worker.
func (o *Owner) Wait(ctx context.Context, h Handle) (Result, error) {
	if !o.owns(h) {
		return Result{}, ErrHandle
	}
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
	o.stop(h.entry, reason)
	o.mu.Unlock()
	return o.Wait(ctx, h)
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
