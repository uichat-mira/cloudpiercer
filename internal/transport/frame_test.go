package transport

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

type chunkReader struct{ r io.Reader }

func (r chunkReader) Read(p []byte) (int, error) {
	return r.r.Read(p[:min(len(p), 3)])
}

type chunkWriter struct{ w io.Writer }

func (w chunkWriter) Write(p []byte) (int, error) {
	return w.w.Write(p[:min(len(p), 2)])
}

type stalledWriter struct{}

func (stalledWriter) Write([]byte) (int, error) { return 0, nil }

func TestFrameBoundaries(t *testing.T) {
	var wire bytes.Buffer
	for _, p := range [][]byte{[]byte("first"), []byte("second"), bytes.Repeat([]byte{7}, PreAuthFrameSize)} {
		if err := WriteFrame(chunkWriter{&wire}, p, PreAuthFrameSize); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range [][]byte{[]byte("first"), []byte("second"), bytes.Repeat([]byte{7}, PreAuthFrameSize)} {
		got, err := ReadFrame(chunkReader{&wire}, PreAuthFrameSize)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("frame mismatch: %v", err)
		}
	}
	if _, err := ReadFrame(&wire, PreAuthFrameSize); !errors.Is(err, io.EOF) {
		t.Fatalf("end: %v", err)
	}
}

func TestReadRejectsBadFrames(t *testing.T) {
	for _, tc := range []struct {
		name  string
		data  []byte
		limit uint32
		want  error
	}{
		{"zero", []byte{0, 0, 0, 0}, PreAuthFrameSize, ErrEmptyFrame},
		{"oversize before payload", binary.BigEndian.AppendUint32(nil, PreAuthFrameSize+1), PreAuthFrameSize, ErrFrameTooLarge},
		{"huge", []byte{255, 255, 255, 255}, MaxFrameSize, ErrFrameTooLarge},
		{"truncated header", []byte{0, 0}, PreAuthFrameSize, io.ErrUnexpectedEOF},
		{"truncated payload", []byte{0, 0, 0, 3, 1}, PreAuthFrameSize, io.ErrUnexpectedEOF},
		{"invalid limit", nil, 0, ErrInvalidLimit},
		{"limit above hard ceiling", nil, MaxFrameSize + 1, ErrInvalidLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ReadFrame(bytes.NewReader(tc.data), tc.limit); !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
		})
	}
}

func TestWriteRejectsBadFrames(t *testing.T) {
	var wire bytes.Buffer
	if err := WriteFrame(&wire, nil, PreAuthFrameSize); !errors.Is(err, ErrEmptyFrame) {
		t.Fatal(err)
	}
	if err := WriteFrame(&wire, make([]byte, PreAuthFrameSize+1), PreAuthFrameSize); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatal(err)
	}
	if err := WriteFrame(&wire, []byte("x"), 0); !errors.Is(err, ErrInvalidLimit) {
		t.Fatal(err)
	}
	if wire.Len() != 0 {
		t.Fatal("invalid frame wrote bytes")
	}
	if err := WriteFrame(stalledWriter{}, []byte("x"), PreAuthFrameSize); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
}

func TestFrameLoopbackTCP(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		c, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		p, err := ReadFrame(c, PreAuthFrameSize)
		if err == nil {
			err = WriteFrame(c, p, PreAuthFrameSize)
		}
		done <- err
	}()
	c, err := net.DialTimeout("tcp", listener.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	want := []byte("reverse transport smoke")
	if err := WriteFrame(c, want, PreAuthFrameSize); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFrame(c, PreAuthFrameSize)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %q err %v", got, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func BenchmarkFrameWrite(b *testing.B) {
	p := make([]byte, 4096)
	b.ReportAllocs()
	b.SetBytes(int64(len(p)))
	for b.Loop() {
		if err := WriteFrame(io.Discard, p, MaxFrameSize); err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkFrameRead(b *testing.B) {
	var wire bytes.Buffer
	p := make([]byte, 4096)
	if err := WriteFrame(&wire, p, MaxFrameSize); err != nil {
		b.Fatal(err)
	}
	reader := bytes.NewReader(nil)
	b.ReportAllocs()
	b.SetBytes(int64(len(p)))
	for b.Loop() {
		reader.Reset(wire.Bytes())
		if _, err := ReadFrame(reader, MaxFrameSize); err != nil {
			b.Fatal(err)
		}
	}
}

func TestREL030DirectionalFrameBounds(t *testing.T) {
	payload := bytes.Repeat([]byte{1}, MaxRequestFrameSize+1)
	var wire bytes.Buffer
	if err := WriteFrame(&wire, payload, MaxRequestFrameSize); err == nil {
		t.Fatal("oversized request accepted")
	}
	if err := WriteFrame(&wire, payload, MaxFrameSize); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFrame(bytes.NewReader(wire.Bytes()), MaxRequestFrameSize); err == nil {
		t.Fatal("oversized inbound request accepted")
	}
	got, err := ReadFrame(&wire, MaxFrameSize)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("bounded result rejected: %v", err)
	}
}
