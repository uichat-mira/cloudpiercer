package localprocess

import (
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/uichat-mira/cloudpiercer/internal/localsession"
	"tuios.dev/vt"
)

// terminalScreen is a passive, per-ConPTY screen observation, not a second
// output history or terminal transport. Only the capture goroutine touches it.
// The existing raw output record and native child input remain authoritative.
type terminalScreen struct {
	emulator *vt.Emulator
	moved    bool
}

func newTerminalScreen(width, height int) *terminalScreen {
	s := &terminalScreen{emulator: vt.NewEmulator(width, height)}
	s.emulator.DiscardScrollback()
	s.emulator.SetCallbacks(vt.Callbacks{
		CursorPosition: func(old, next uv.Position) {
			if old != next {
				s.moved = true
			}
		},
		ScreenClear: func() { s.moved = true },
		AltScreen:   func(bool) { s.moved = true },
	})
	// Graphics are not part of the textual observation. Use the library's
	// handler overrides so kitty file media cannot open host files and
	// image payloads cannot create a second retained graphics store.
	s.emulator.RegisterApcHandler(func([]byte) bool { return true })
	s.emulator.RegisterDcsHandler(int('q'), func(ansi.Params, []byte) bool { return true })
	return s
}
func (s *terminalScreen) line() string {
	p := s.emulator.CursorPosition()
	var b strings.Builder
	for x := 0; x < p.X; x++ {
		c := s.emulator.CellAt(x, p.Y)
		if c == nil || c.Content == "" {
			b.WriteByte(' ')
		} else {
			b.WriteString(c.Content)
			if c.Width > 1 {
				x += c.Width - 1
			}
		}
	}
	return b.String()
}
func (s *terminalScreen) close() { _ = s.emulator.Close() }
func (s *terminalScreen) observe(data []byte) (prompt string, changed bool, err error) {
	before := s.line()
	s.moved = false
	if _, err = s.emulator.Write(data); err != nil {
		return "", false, err
	}
	// This is an observer of a live Windows console, not a terminal input
	// producer. Drain generated replies; never inject synthetic input into
	// the native console or share clipboard/notification state.
	_ = s.emulator.TakeResponses()
	after := s.line()
	return localsession.VisiblePrompt(after), s.moved || before != after, nil
}

func (m *publication) observeTerminal(screen *terminalScreen, data []byte) error {
	m.publication.Lock()
	defer m.publication.Unlock()
	prompt, changed, err := screen.observe(data)
	if err != nil {
		return err
	}
	m.expected += uint64(len(data))
	m.terminalPrompt = prompt
	if changed && prompt != "" {
		m.terminalMark = m.expected
	}
	return nil
}
