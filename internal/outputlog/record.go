// Package outputlog records supplied text and exit events in memory.
// It has no process, stream, clock or session registry of its own.
//
// Adapted from Desktop Commander v0.3.5 src/terminal-manager.ts
// (appendToLineBuffer, readOutputPaginated and readFromLineBuffer),
// d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package outputlog

import (
	"errors"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Local limits are in UTF-8 bytes. Count separators, including inserted
// breaks, against the byte budget. Bound empty lines separately.
const (
	MaxChunkBytes    = 64 << 10
	MaxLineBytes     = 16 << 10
	MaxRetainedBytes = 256 << 10
	MaxRetainedLines = 4096
	defaultLength    = 1000
)

var (
	ErrClosed        = errors.New("output record closed")
	ErrTooLarge      = errors.New("output chunk exceeds local limit")
	ErrInvalidText   = errors.New("expected plain UTF-8 text")
	ErrInvalidExit   = errors.New("exit already recorded or precedes start")
	ErrInvalidLength = errors.New("negative output page length")
)

// Record owns a single timeline. Use New and do not copy the record.
type Record struct {
	mu   sync.Mutex
	data *buffer
}

type buffer struct {
	started     time.Time
	exit        *Exit
	lines       [MaxRetainedLines]string // terminated lines, oldest at head
	head, count int
	open        []byte // unfinished last line, omitted from totals when empty
	size        int
	evicted     uint64
}

// Exit is the supplied numeric completion and elapsed time at that event.
type Exit struct {
	Code      int
	RuntimeMS int64
}

func New(start time.Time) *Record {
	return &Record{data: &buffer{started: start, open: make([]byte, 0, MaxLineBytes)}}
}

// Append accepts one complete UTF-8 chunk. LF separates lines. A chunk may
// arrive after an exit event. Reject malformed input before changing any state.
func (r *Record) Append(text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.data
	if b == nil {
		return ErrClosed
	}
	if len(text) > MaxChunkBytes {
		return ErrTooLarge
	}
	if !utf8.ValidString(text) {
		return ErrInvalidText
	}
	for _, ch := range text {
		if unicode.IsControl(ch) && ch != '\n' && ch != '\r' && ch != '\t' {
			return ErrInvalidText
		}
	}
	for text != "" {
		part, rest, newline := strings.Cut(text, "\n")
		for part != "" {
			n := min(len(part), MaxLineBytes-len(b.open))
			for n > 0 && n < len(part) && !utf8.RuneStart(part[n]) {
				n--
			}
			b.open = append(b.open, part[:n]...)
			b.size += n
			part = part[n:]
			if part != "" {
				b.finishLine()
			}
		}
		if newline {
			b.finishLine()
		}
		text = rest
	}
	for b.size > MaxRetainedBytes || b.total() > MaxRetainedLines {
		b.evict()
	}
	return nil
}

func (b *buffer) total() int {
	if len(b.open) > 0 {
		return b.count + 1
	}
	return b.count
}

func (b *buffer) finishLine() {
	if b.count == len(b.lines) {
		b.evict()
	}
	b.lines[(b.head+b.count)%len(b.lines)] = string(b.open)
	b.open = b.open[:0]
	b.count++
	b.size++ // LF or a forced break
}

func (b *buffer) evict() {
	b.size -= len(b.lines[b.head]) + 1
	b.lines[b.head] = ""
	b.head = (b.head + 1) % len(b.lines)
	b.count--
	b.evicted++
}

// RecordExit fixes completion metadata without changing any cursor or text.
func (r *Record) RecordExit(at time.Time, code int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.data
	if b == nil {
		return ErrClosed
	}
	if b.exit != nil || at.Before(b.started) {
		return ErrInvalidExit
	}
	b.exit = &Exit{Code: code, RuntimeMS: at.Sub(b.started).Milliseconds()}
	return nil
}

// Close releases retained output and invalidates all cursors. It is idempotent.
func (r *Record) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data = nil
}
