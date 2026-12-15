package localprocess

import "testing"

func TestWindowsVTScreenPublication(t *testing.T) {
	s := newTerminalScreen(91, 37)
	defer s.close()
	m := &publication{terminal: true}
	feed := func(text string, want string) {
		t.Helper()
		if err := m.observeTerminal(s, []byte(text)); err != nil {
			t.Fatal(err)
		}
		if got := m.PublishedPrompt(); got != "" {
			t.Fatalf("unpublished prompt %q", got)
		}
		m.Published(len(text))
		if got := m.PublishedPrompt(); got != want {
			t.Fatalf("prompt %q want %q", got, want)
		}
	}
	feed("\x1b[2J\x1b[H>>> ", ">>> ")
	mark := m.Mark()
	feed("\x1b[6n", ">>> ")
	if p := m.PublishedPromptSince(mark); p != "" {
		t.Fatal("query refreshed old prompt", p)
	}
	feed("turn-1\r\nreply:turn-1\r\n>>>\x1b[9X", "")
	feed("\x1b[1C", ">>> ")
	if p := m.PublishedPromptSince(mark); p != ">>> " {
		t.Fatal(p)
	}
	mark = m.Mark()
	feed("turn-2\r\nreply:turn-2\r\n>>>\x1b[9X\x1b[1C", ">>> ")
	if p := m.PublishedPromptSince(mark); p != ">>> " {
		t.Fatal(p)
	}
	feed("\r\x1b[2Kworking", "")
	feed("\x1b[?1049h\x1b[H>>> ", ">>> ")
	feed("\x1b[?1049l", "")
	if s.emulator.ScrollbackLen() != 0 {
		t.Fatal("screen retained history")
	}
}
