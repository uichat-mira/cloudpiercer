//go:build windows || darwin || (linux && !android)

package localprocess

import (
	"sync"

	"github.com/uichat-mira/cloudpiercer/internal/localsession"
)

type publication struct {
	hints               localsession.StreamHints
	publication         sync.Mutex
	expected, published uint64
	terminal            bool
	terminalPrompt      string
	terminalMark        uint64
}

func (m *publication) Prompt() string {
	m.publication.Lock()
	defer m.publication.Unlock()
	if m.terminal {
		return m.terminalPrompt
	}
	return m.hints.Prompt()
}

func (m *publication) Mark() [2]uint64 {
	m.publication.Lock()
	defer m.publication.Unlock()
	if m.terminal {
		return [2]uint64{m.expected, 0}
	}
	return m.hints.Mark()
}

// Published is called by the owner after the corresponding decoded bytes
// reach the retained record. A pipe read alone is not a publication.
func (m *publication) Published(n int) {
	m.publication.Lock()
	defer m.publication.Unlock()
	m.published += uint64(n)
}

func (m *publication) PublishedPrompt() string {
	return m.PublishedPromptSince([2]uint64{})
}

func (m *publication) PublishedPromptSince(mark [2]uint64) string {
	m.publication.Lock()
	defer m.publication.Unlock()
	if m.published < m.expected {
		return ""
	}
	if m.terminal {
		if m.terminalMark <= mark[0] {
			return ""
		}
		return m.terminalPrompt
	}
	return m.hints.PromptSince(mark)
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

func (m *publication) observe(turn uint64, batch [2][]byte) {
	m.publication.Lock()
	m.expected += uint64(len(batch[0]) + len(batch[1]))
	m.hints.ObserveBatch(turn, [2]string{string(batch[0]), string(batch[1])})
	m.publication.Unlock()
}
