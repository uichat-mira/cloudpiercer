// Package transport contains Cloudpiercer's bounded transport primitives.
package transport

import (
	"encoding/binary"
	"errors"
	"io"
)

// The framing format derives from SINGING-AKIBA/tunnel internal/msg/msg.go.
// Authentication and message semantics belong to the caller.
const (
	// Native DC reads up to 10 MiB per file; allow its base64/JSON
	// representation without raising the inbound request or pre-auth budget.
	MaxFrameSize        = 16 << 20
	MaxRequestFrameSize = 4 << 20
	PreAuthFrameSize    = 16 << 10
)

var (
	ErrInvalidLimit  = errors.New("invalid frame limit")
	ErrEmptyFrame    = errors.New("empty frame")
	ErrFrameTooLarge = errors.New("frame too large")
)

// ReadFrame checks the declared length before allocating any payload.
// Pass a smaller limit for unauthenticated peers.
func ReadFrame(r io.Reader, limit uint32) ([]byte, error) {
	if limit == 0 || limit > MaxFrameSize {
		return nil, ErrInvalidLimit
	}
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 {
		return nil, ErrEmptyFrame
	}
	if n > limit {
		return nil, ErrFrameTooLarge
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// WriteFrame emits a complete frame, including on short writes.
// Concurrent writers must serialize entire frames at the session boundary.
// After a write failure the caller must discard the stream.
func WriteFrame(w io.Writer, payload []byte, limit uint32) error {
	if limit == 0 || limit > MaxFrameSize {
		return ErrInvalidLimit
	}
	if len(payload) == 0 {
		return ErrEmptyFrame
	}
	if len(payload) > int(limit) {
		return ErrFrameTooLarge
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(payload)))
	if err := writeFull(w, header[:]); err != nil {
		return err
	}
	return writeFull(w, payload)
}

func writeFull(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if n < 0 || n > len(data) {
			return io.ErrShortWrite
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
