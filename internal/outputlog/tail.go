package outputlog

import (
	"strings"

	"github.com/gammazero/deque"
)

// TextTail is a temporary response accumulator. It does not own session
// history. Unlike whole-line eviction, responses retain a character suffix.
type TextTail struct {
	chunks deque.Deque[string]
	units  int
}

func (t *TextTail) Append(text string, limit, keep int) {
	if text == "" {
		return
	}
	t.chunks.PushBack(text)
	t.units += UTF16Units(text)
	if t.units <= limit {
		return
	}
	for t.units > keep {
		front := t.chunks.Front()
		n := UTF16Units(front)
		if n <= t.units-keep {
			t.chunks.PopFront()
			t.units -= n
			continue
		}
		// Round a cut inside a surrogate pair to the next full scalar.
		drop := t.units - keep
		cut := len(front)
		for i, r := range front {
			if drop <= 0 {
				cut = i
				break
			}
			u := 1
			if r > 0xffff {
				u = 2
			}
			drop -= u
			t.units -= u
		}
		if cut == len(front) {
			t.chunks.PopFront()
		} else {
			t.chunks.Set(0, strings.Clone(front[cut:]))
		}
	}
}
func (t *TextTail) String() string {
	var out strings.Builder
	for i := 0; i < t.chunks.Len(); i++ {
		out.WriteString(t.chunks.At(i))
	}
	return out.String()
}
func (t *TextTail) Len() int { return t.units }
