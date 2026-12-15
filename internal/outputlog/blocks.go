package outputlog

import (
	"sort"
	"strings"

	"github.com/gammazero/deque"
)

// One deque element holds contiguous complete lines. The library owns
// indexing, growth and front removal; only DC line and byte positions live here.
const blockBytes = 64 << 10

type lineBlock struct {
	first, start uint64
	text         []byte // complete lines, including LF
	ends         []uint32
}

func (b *lineBlock) endLine() uint64 { return b.first + uint64(len(b.ends)) }
func (b *lineBlock) endByte() uint64 { return b.start + uint64(len(b.text)) }
func (b *lineBlock) line(i uint64) []byte {
	n := int(i - b.first)
	start := uint32(0)
	if n > 0 {
		start = b.ends[n-1]
	}
	return b.text[start : b.ends[n]-1]
}

type lineBlocks struct{ q deque.Deque[*lineBlock] }

func (l *lineBlocks) push(line, offset uint64, text []byte) {
	var b *lineBlock
	if l.q.Len() > 0 {
		b = l.q.Back()
	}
	if b == nil || len(b.text)+len(text)+1 > blockBytes {
		b = &lineBlock{first: line, start: offset}
		l.q.PushBack(b)
	}
	b.text = append(b.text, text...)
	b.text = append(b.text, '\n')
	b.ends = append(b.ends, uint32(len(b.text)))
}

func (l *lineBlocks) at(line uint64) []byte {
	i := sort.Search(l.q.Len(), func(i int) bool { return l.q.At(i).endLine() > line })
	return l.q.At(i).line(line)
}

func (l *lineBlocks) front(line uint64) []byte { return l.q.Front().line(line) }
func (l *lineBlocks) discardBefore(line uint64) {
	if l.q.Len() > 0 && l.q.Front().endLine() <= line {
		l.q.PopFront()
	}
}

func (l *lineBlocks) writeSince(out *strings.Builder, offset uint64) {
	i := sort.Search(l.q.Len(), func(i int) bool { return l.q.At(i).endByte() > offset })
	for ; i < l.q.Len(); i++ {
		b := l.q.At(i)
		out.Write(b.text[max(offset, b.start)-b.start:])
	}
}

// UTF16Units matches JavaScript string.length for valid UTF-8.
func UTF16Units(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}

// Split at a complete Unicode scalar. At a surrogate-pair boundary this
// differs from JS by at most one unit, preserving valid UTF-8 on the wire.
func unitPrefix(s string, budget int) (int, int) {
	units := 0
	for i, r := range s {
		n := 1
		if r > 0xffff {
			n = 2
		}
		if units+n > budget {
			return i, units
		}
		units += n
	}
	return len(s), units
}
