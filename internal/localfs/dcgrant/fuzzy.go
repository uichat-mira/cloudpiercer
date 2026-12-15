//go:build linux || darwin || windows

// Desktop Commander v0.3.5 src/tools/fuzzySearchCore.ts and edit.ts.
// MIT © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE and docs/evidence/rel017/fuzzy.md.
package dcgrant

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	levenshtein "github.com/ka-weihe/fast-levenshtein"
	"unicode/utf16"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

func fuzzyAdvice(ctx context.Context, path string, data []byte, old string) (string, error) {
	// DC passes the original query to fuzzy search, even on CRLF files.
	if len(data) > 1<<20 || len(old) > 4096 {
		return "", localfs.ErrFileLimit
	}
	query := utf16.Encode([]rune(old))
	text := utf16.Encode([]rune(string(data)))
	search := newFuzzySearch(query)
	match, dist, err := search.closest(ctx, text)
	if err != nil {
		return "", err
	}
	// JS substring may cut a surrogate pair. Do not present invented text.
	if len(match) > 0 && (match[0] >= 0xdc00 && match[0] <= 0xdfff || match[len(match)-1] >= 0xd800 && match[len(match)-1] <= 0xdbff) {
		return "", errors.ErrUnsupported
	}
	value := string(utf16.Decode(match))
	score := 1 - float64(dist)/float64(max(len(query), len(match)))
	percent := int(math.Round(score * 100))
	var msg string
	if score >= 0.7 {
		msg = fmt.Sprintf("Exact match not found, but found a similar text with %d%% similarity:\n\nDifferences:\n%s\n\nTo replace this text, use the exact text found in the file.", percent, editDiff(old, value))
	} else {
		msg = fmt.Sprintf("Search content not found in %s. The closest match was \"%s\" with only %d%% similarity, which is below the 70%% threshold.", path, value, percent)
	}
	if len(msg) > maxPage {
		return "", localfs.ErrFileLimit
	}
	return msg, nil
}

// The upstream Go package uses a package-global mutable scratch table.
// Serialize only a distance calculation, not the file edit or the search.
var distanceMu sync.Mutex

type fuzzySearch struct {
	query        []uint16
	alphabet     map[uint16]rune
	encodedQuery string
}

func newFuzzySearch(query []uint16) *fuzzySearch {
	// JS compares UTF-16 code units; the Go library compares BMP runes.
	// Give every distinct query unit a unique non-surrogate rune, and
	// map units absent from the query to zero. Equality against the query
	// is unchanged. The existing query length limit keeps codes below
	// the surrogate range. This also handles isolated surrogate units
	// at candidate slice boundaries without losing their identity.
	s := &fuzzySearch{query: query, alphabet: make(map[uint16]rune)}
	for _, unit := range query {
		if s.alphabet[unit] == 0 {
			s.alphabet[unit] = rune(len(s.alphabet) + 1)
		}
	}
	s.encodedQuery = s.encode(query)
	return s
}

func (s *fuzzySearch) encode(text []uint16) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, unit := range text {
		b.WriteRune(s.alphabet[unit])
	}
	return b.String()
}

// Follow DC's overlapping halves, preferring the right on ties. Stop when
// neither child improves on its parent, then trim left before right.
func (s *fuzzySearch) closest(ctx context.Context, text []uint16) ([]uint16, int, error) {
	best := math.MaxInt
	for len(text) > 2*len(s.query) {
		mid := len(text) / 2
		left, right := text[:mid+len(s.query)], text[mid-len(s.query):]
		l, err := s.distance(ctx, left)
		if err != nil {
			return nil, 0, err
		}
		r, err := s.distance(ctx, right)
		if err != nil {
			return nil, 0, err
		}
		if min(l, r) >= best {
			break
		}
		if l < r {
			text, best = left, l
		} else {
			text, best = right, r
		}
	}
	if best == math.MaxInt {
		var err error
		best, err = s.distance(ctx, text)
		if err != nil {
			return nil, 0, err
		}
	}
	for _, trimLeft := range []bool{true, false} {
		for len(text) > 0 {
			next := text[:len(text)-1]
			if trimLeft {
				next = text[1:]
			}
			d, err := s.distance(ctx, next)
			if err != nil {
				return nil, 0, err
			}
			if d >= best {
				break
			}
			text, best = next, d
		}
	}
	return text, best, nil
}

// Delegate distance to the original MIT-licensed Go package. The DP-cell
// budget belonged to the retired quadratic implementation. Keep the
// existing input bounds and honor cancellation between comparisons.
func (s *fuzzySearch) distance(ctx context.Context, text []uint16) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(text) == 0 {
		return len(s.query), nil
	}
	if len(s.query) == 0 {
		return len(text), nil
	}
	encoded := s.encode(text)
	distanceMu.Lock()
	defer distanceMu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	d := levenshtein.Distance(s.encodedQuery, encoded)
	return d, ctx.Err()
}

// Keep the prefix/suffix markers on whole Unicode characters in UTF-8.
func editDiff(old, value string) string {
	a, b := []rune(old), []rune(value)
	start, end := 0, 0
	n := min(len(a), len(b))
	for start < n && a[start] == b[start] {
		start++
	}
	for end < n-start && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	return fmt.Sprintf("%s{-%s-}{+%s+}%s", string(a[:start]), string(a[start:len(a)-end]), string(b[start:len(b)-end]), string(a[len(a)-end:]))
}
