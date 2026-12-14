package localsession

// Single-stream text observations adapted from Desktop Commander v0.3.5
// src/utils/process-detection.ts (d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b).
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Match the upstream JavaScript tail bound in UTF-16 code units. This is
// separate from outputlog's line wrapping and never consumes a cursor.
type streamTail struct {
	units       [4096]uint16
	next, count int
}

func (t *streamTail) push(unit uint16) {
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

func (t *streamTail) prompt() string {
	if t.count == 0 {
		return ""
	}
	units := t.units[:t.count]
	if t.count == len(t.units) {
		units = append(t.units[t.next:len(t.units):len(t.units)], t.units[:t.next]...)
	}
	text := string(utf16.Decode(units))
	if strings.TrimFunc(text, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' }) == "" {
		return ""
	}
	line := text[strings.LastIndexByte(text, '\n')+1:]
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
