package localprovider

import (
	"errors"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
	"io"
	"testing"
)

type streamProbe struct{ consumed int }

func (p *streamProbe) Read(b []byte) (int, error) { p.consumed += len(b); return len(b), nil }

func TestURLStopsAtTransportFrame(t *testing.T) {
	p := new(streamProbe)
	if err := copyResponse(io.Discard, p); !errors.Is(err, transport.ErrFrameTooLarge) || p.consumed != transport.MaxFrameSize+1 {
		t.Fatal(err, p.consumed)
	}
	if err := copyResponse(io.Discard, io.LimitReader(p, transport.MaxFrameSize)); err != nil {
		t.Fatal(err)
	}
}
