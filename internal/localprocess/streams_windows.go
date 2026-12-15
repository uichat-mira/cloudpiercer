package localprocess

import (
	"errors"
	"io"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

type mergedOutput struct {
	*io.PipeReader
	publication
	files      [2]io.ReadCloser
	stop, done chan struct{}
	once       sync.Once
	closeErr   error
}

type streamEvent struct {
	index int
	data  []byte
	end   bool
	err   error
}

func mergeWindowsOutput(stdout, stderr io.ReadCloser) *mergedOutput {
	return mergeWindowsStreams(stdout, stderr, nil)
}
func mergeWindowsStreams(stdout, stderr io.ReadCloser, screen *terminalScreen) *mergedOutput {
	r, w := io.Pipe()
	m := &mergedOutput{PipeReader: r, files: [2]io.ReadCloser{stdout, stderr}, stop: make(chan struct{}), done: make(chan struct{})}
	m.terminal = screen != nil
	go func() {
		defer close(m.done)
		if screen != nil {
			defer screen.close()
		}
		var readers sync.WaitGroup
		events := make(chan streamEvent, 2)
		for i, f := range m.files {
			if f == nil {
				continue
			}
			readers.Go(func() { m.readStream(i, f, events) })
		}
		err := m.collect(w, events, screen)
		// A failed publication must release blocked readers, too.
		m.once.Do(func() {
			close(m.stop)
			m.closeErr = m.closeFiles()
		})
		readers.Wait()
		w.CloseWithError(err)
	}()
	return m
}

func (m *mergedOutput) readStream(i int, f io.ReadCloser, events chan<- streamEvent) {
	send := func(event streamEvent) bool {
		select {
		case events <- event:
			return true
		case <-m.stop:
			return false
		}
	}
	var data []byte
	decoder := transform.NewWriter(writerFunc(func(b []byte) (int, error) { data = append(data, b...); return len(b), nil }), unicode.UTF8.NewDecoder())
	buf := make([]byte, 32<<10)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			_, e := decoder.Write(buf[:n])
			if e != nil {
				err = e
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = decoder.Close()
			}
			send(streamEvent{index: i, data: data, end: true, err: err})
			return
		}
		if len(data) > 0 {
			if !send(streamEvent{index: i, data: data}) {
				return
			}
			data = nil
		}
	}
}

func (m *mergedOutput) collect(w *io.PipeWriter, events <-chan streamEvent, screen *terminalScreen) error {
	remaining := 2
	closed := [2]bool{}
	if m.files[1] == nil {
		remaining--
		closed[1] = true
	}
	var turn uint64
	for remaining > 0 {
		var event streamEvent
		select {
		case <-m.stop:
			return nil
		case event = <-events:
		}
		var batch [2][]byte
		accept := func(e streamEvent) error {
			batch[e.index] = append(batch[e.index], e.data...)
			if e.end {
				remaining--
				closed[e.index] = true
			}
			return e.err
		}
		if err := accept(event); err != nil {
			return err
		}
		other := 1 - event.index
		// Match Unix's bounded coalescing for prompt-first paired streams.
		if !closed[other] && localsession.PromptCandidate(string(batch[event.index])) {
			timer := time.NewTimer(25 * time.Millisecond)
			select {
			case e := <-events:
				if err := accept(e); err != nil {
					timer.Stop()
					return err
				}
			case <-timer.C:
			case <-m.stop:
				timer.Stop()
				return nil
			}
			timer.Stop()
		}
		turn++
		if screen != nil {
			if err := m.observeTerminal(screen, batch[0]); err != nil {
				return err
			}
		} else {
			m.observe(turn, batch)
		}
		for _, b := range batch {
			if len(b) > 0 {
				if _, err := w.Write(b); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (m *mergedOutput) Close() error {
	_ = m.PipeReader.Close()
	m.once.Do(func() { close(m.stop); m.closeErr = m.closeFiles() })
	<-m.done
	return m.closeErr
}

func (m *mergedOutput) closeFiles() error {
	var err error
	for _, f := range m.files {
		if f != nil {
			err = errors.Join(err, f.Close())
		}
	}
	return err
}
