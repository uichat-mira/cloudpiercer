//go:build linux || darwin || windows

package dcgrant

import (
	"context"
	"math/rand"
	"strings"
	"sync"
	"testing"
)

// Reference DP is test-only. Compare the dependency with DC's UTF-16
// code-unit semantics, including candidate boundaries that split surrogates.
func referenceDistance(a, b []uint16) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i, c := range a {
		diag := row[0]
		row[0] = i + 1
		for j, q := range b {
			sub := diag
			if c != q {
				sub++
			}
			diag = row[j+1]
			row[j+1] = min(diag+1, row[j]+1, sub)
		}
	}
	return row[len(b)]
}

func TestFuzzyDistanceLibrary(t *testing.T) {
	rng := rand.New(rand.NewSource(17))
	alphabet := []uint16{0, 1, 'a', 'b', '中', 0x00e9, 0x0301, 0xd800, 0xd83d, 0xde00, 0xffff}
	pairs := make([][2][]uint16, 1024)
	for i := range pairs {
		for j := range pairs[i] {
			a := make([]uint16, rng.Intn(300))
			for k := range a {
				a[k] = alphabet[rng.Intn(len(alphabet))]
			}
			pairs[i][j] = a
		}
	}
	// Also force >127 distinct query units and multi-byte Go encodings.
	a := make([]uint16, 512)
	for i := range a {
		a[i] = uint16(i) + 0xd700
	}
	pairs = append(pairs, [2][]uint16{a, a[1:]}, [2][]uint16{a, []uint16{}})
	// Concurrent independent searches must not share mutable scratch state.
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Go(func() {
			for i := worker; i < len(pairs); i += 8 {
				q, c := pairs[i][0], pairs[i][1]
				want := referenceDistance(q, c)
				got, err := newFuzzySearch(q).distance(t.Context(), c)
				if err != nil || got != want {
					t.Errorf("pair %d: got %d %v want %d", i, got, err, want)
				}
			}
		})
	}
	wg.Wait()
}

func TestFuzzyFormerWorkLimit(t *testing.T) {
	// This input previously exceeded the DP cell budget. Replacing the
	// distance implementation must make it usable, with read-only advice.
	for _, tc := range []struct {
		name, text, query string
		percent           string
	}{
		{"source", strings.Repeat("func example() { println(\"hello\") }\n", 2000), strings.Repeat("func exampl() { println(\"hello\") }\n", 8), "97% similarity"},
		{"dissimilar", strings.Repeat("x", 4000), strings.Repeat("y", 2048), "0% similarity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg, err := fuzzyAdvice(t.Context(), "medium.txt", []byte(tc.text), tc.query)
			if err != nil || !strings.Contains(msg, tc.percent) {
				t.Fatalf("advice: %v %q", err, msg)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := fuzzyAdvice(ctx, "sample", []byte("hello"), "hallo"); err != context.Canceled {
		t.Fatal(err)
	}
}
