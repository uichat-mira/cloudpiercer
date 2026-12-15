package localsession

// Single-stream text observations adapted from Desktop Commander v0.3.5
// src/utils/process-detection.ts (d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b).
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.

import (
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
)

// Match the upstream JavaScript tail bound in UTF-16 code units. This is
// separate from outputlog's line wrapping and never consumes a cursor.
type streamTail struct {
	units       [4096]uint16
	next, count int
	total       uint64
}

func (t *streamTail) push(unit uint16) {
	t.total++
	t.units[t.next] = unit
	t.next = (t.next + 1) % len(t.units)
	t.count = min(t.count+1, len(t.units))
}

func (t *streamTail) append(text string) {
	for _, r := range text {
		if r <= 0xffff {
			t.push(uint16(r))
		} else {
			hi, lo := utf16.EncodeRune(r)
			t.push(uint16(hi))
			t.push(uint16(lo))
		}
	}
}

var prompts = []string{
	">>> ", "... ", "> ", "| ", "+ ", "julia> ", "       ", "$ ", "# ", "% ",
	"mysql> ", "    -> ", "=# ", "-# ", "redis> ", ">> ",
}

var onlyPrompts = func() *regexp.Regexp {
	literals := make([]string, len(prompts))
	for i, p := range prompts {
		literals[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile("^(?:" + strings.Join(literals, "|") + ")+$")
}()

// These patterns recognize punctuation in plain output only.
var locationPrompt = regexp.MustCompile(`(?:PS [^<>|\n]*[\\/:][^<>|\n]*>>? |^[A-Za-z]:\\[^<>|"*?\n]*>)$`)

func (t *streamTail) prompt() string { return t.promptSince(0) }

func (t *streamTail) promptSince(mark uint64) string {
	if t.count == 0 {
		return ""
	}
	units := t.units[:t.count]
	if t.count == len(t.units) {
		units = append(t.units[t.next:len(t.units):len(t.units)], t.units[:t.next]...)
	}
	if mark >= t.total {
		return ""
	}
	if n := t.total - mark; n < uint64(len(units)) {
		units = units[len(units)-int(n):]
	}
	text := string(utf16.Decode(units))
	if strings.TrimFunc(text, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' }) == "" {
		return ""
	}
	return findPrompt(text[strings.LastIndexByte(text, '\n')+1:])
}

// VisiblePrompt applies the same prompt vocabulary to a rendered cursor line.
func VisiblePrompt(line string) string {
	if strings.TrimSpace(line) == "" {
		return ""
	}
	return findPrompt(line)
}

func findPrompt(line string) string {
	candidates := []string{">>> ", "julia> ", "mysql> ", "redis> ", "$ ", "# ", "% "}
	if onlyPrompts.MatchString(line) {
		candidates = prompts
	}
	for _, p := range candidates {
		if strings.HasSuffix(line, p) {
			return p
		}
	}
	if locationPrompt.MatchString(line) {
		return "> "
	}
	return ""
}

// StreamHints retains the original per-stream tail and considers only
// streams delivered by the most recent poll that delivered decoded text.
// The output record stays independent of these small state observations.
type StreamHints struct {
	mu    sync.Mutex
	tails [2]streamTail
	turns [2]uint64
}

func (s *StreamHints) ObserveBatch(turn uint64, text [2]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, chunk := range text {
		if chunk != "" {
			s.tails[i].append(chunk)
			s.turns[i] = turn
		}
	}
}

// Mark is an absolute per-stream character position, independent of buffer eviction.
func (s *StreamHints) Mark() [2]uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return [2]uint64{s.tails[0].total, s.tails[1].total}
}

func (s *StreamHints) Prompt() string { return s.PromptSince([2]uint64{}) }

func (s *StreamHints) PromptSince(mark [2]uint64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var last uint64
	for i := range s.tails {
		if s.tails[i].total > mark[i] {
			last = max(last, s.turns[i])
		}
	}
	for i := range s.tails {
		if s.turns[i] == last {
			if p := s.tails[i].promptSince(mark[i]); p != "" {
				return p
			}
		}
	}
	return ""
}

// PromptCandidate identifies a fresh chunk ending in a recognized prompt.
// A native readiness loop uses this to collect adjacent output from the
// other pipe before publishing a prompt-first response.
func PromptCandidate(text string) bool {
	return findPrompt(text[strings.LastIndexByte(text, '\n')+1:]) != ""
}
