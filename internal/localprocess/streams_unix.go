//go:build darwin || (linux && !android)

package localprocess

import (
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"golang.org/x/sys/unix"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// One native poll observes the set of ready pipes, just like the upstream
// event-loop delivery turn. The independent decoder for each pipe publishes
// complete characters without waiting on the other pipe.
type mergedOutput struct {
	*io.PipeReader
	hints               localsession.StreamHints
	publication         sync.Mutex
	expected, published uint64
	cancel              *os.File
	done                chan struct{}
	once                sync.Once
	closeErr            error
}

func mergeOutput(stdout, stderr *os.File) (*mergedOutput, error) {
	cancelR, cancelW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	r, w := io.Pipe()
	m := &mergedOutput{PipeReader: r, cancel: cancelW, done: make(chan struct{})}
	go func() {
		defer close(m.done)
		defer stdout.Close()
		if stderr != nil {
			defer stderr.Close()
		}
		defer cancelR.Close()
		w.CloseWithError(m.poll(w, stdout, stderr, cancelR))
	}()
	return m, nil
}

func (m *mergedOutput) Prompt() string { return m.hints.Prompt() }

// Published is called by the owner after the corresponding decoded bytes
// reach the retained record. A pipe read alone is not a publication.
func (m *mergedOutput) Published(n int) {
	m.publication.Lock()
	defer m.publication.Unlock()
	m.published += uint64(n)
}

func (m *mergedOutput) PublishedPrompt() string {
	return m.PublishedPromptSince([2]uint64{})
}

func (m *mergedOutput) PublishedPromptSince(mark [2]uint64) string {
	m.publication.Lock()
	defer m.publication.Unlock()
	if m.published < m.expected {
		return ""
	}
	return m.hints.PromptSince(mark)
}

func (m *mergedOutput) poll(w *io.PipeWriter, stdout, stderr, cancel *os.File) error {
	fds := []unix.PollFd{
		{Fd: int32(stdout.Fd()), Events: unix.POLLIN},
		{Fd: -1, Events: unix.POLLIN},
		{Fd: int32(cancel.Fd()), Events: unix.POLLIN},
	}
	files := []*os.File{stdout, stderr}
	// Decoder writes are accumulated for exactly one readiness batch, then
	// both hints become visible before any of the batch reaches outputlog.
	var batch [2][]byte
	decoders := [2]*transform.Writer{}
	for i := range decoders {
		decoders[i] = transform.NewWriter(writerFunc(func(data []byte) (int, error) {
			batch[i] = append(batch[i], data...)
			return len(data), nil
		}), unicode.UTF8.NewDecoder())
	}
	buf := make([]byte, 32<<10)
	remaining := 1
	if stderr != nil {
		fds[1].Fd = int32(stderr.Fd())
		remaining++
	}
	var turn uint64
	for remaining > 0 {
		_, err := unix.Poll(fds, -1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if fds[2].Revents != 0 {
			return nil
		}
		turn++
		read := func(i int) error {
			if fds[i].Fd < 0 {
				return nil
			}
			var n int
			var err error
			if stderr == nil {
				// PTY master uses the native poll above; EIO means the
				// slave has closed on Linux (Darwin may return EOF).
				n, err = unix.Read(int(fds[i].Fd), buf)
				if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
					return nil
				}
				if errors.Is(err, unix.EIO) || (n == 0 && err == nil) {
					err = io.EOF
				}
			} else {
				n, err = files[i].Read(buf)
			}
			if n > 0 {
				if _, e := decoders[i].Write(buf[:n]); e != nil {
					return e
				}
			}
			if errors.Is(err, io.EOF) {
				if e := decoders[i].Close(); e != nil {
					return e
				}
				fds[i].Fd = -1
				remaining--
				return nil
			}
			return err
		}
		for i := range files {
			if fds[i].Fd < 0 || fds[i].Revents == 0 {
				continue
			}
			if err := read(i); err != nil {
				return err
			}
		}
		// A Go goroutine can wake between the two back-to-back writes of
		// a REPL response, unlike libuv's busy delivery turn. Coalesce a
		// prompt with already arriving output from the other pipe, for
		// at most 25 ms. Never hold ordinary stream chunks or a later
		// output indefinitely; the 300 ms later-output oracle stays distinct.
		for i := range files {
			other := 1 - i
			if len(batch[i]) == 0 || len(batch[other]) != 0 || fds[other].Fd < 0 ||
				!localsession.PromptCandidate(string(batch[i])) {
				continue
			}
			pair := []unix.PollFd{{Fd: fds[other].Fd, Events: unix.POLLIN}, fds[2]}
			deadline := time.Now().Add(25 * time.Millisecond)
			for {
				left := time.Until(deadline)
				if left <= 0 {
					break
				}
				_, err := unix.Poll(pair, int((left+time.Millisecond-1)/time.Millisecond))
				if errors.Is(err, unix.EINTR) {
					continue
				}
				if err != nil {
					return err
				}
				break
			}
			if pair[1].Revents != 0 {
				return nil
			}
			if pair[0].Revents != 0 {
				if err := read(other); err != nil {
					return err
				}
			}
			break
		}
		m.publication.Lock()
		m.expected += uint64(len(batch[0]) + len(batch[1]))
		m.hints.ObserveBatch(turn, [2]string{string(batch[0]), string(batch[1])})
		m.publication.Unlock()
		for i, data := range batch {
			if len(data) > 0 {
				if _, err := w.Write(data); err != nil {
					return err
				}
			}
			batch[i] = batch[i][:0]
		}
	}
	return nil
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

func (m *mergedOutput) Close() error {
	m.once.Do(func() {
		// Closing the writer wakes poll with HUP; closing the merged reader
		// also releases a blocked publication. No descriptor is reused while
		// poll still owns it.
		m.closeErr = errors.Join(m.PipeReader.Close(), m.cancel.Close())
		<-m.done
	})
	return m.closeErr
}
