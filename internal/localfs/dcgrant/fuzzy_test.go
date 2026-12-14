//go:build linux || darwin || windows

package dcgrant_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

func TestEditFuzzyExamples(t *testing.T) {
	data, err := os.ReadFile("../../../docs/evidence/rel017/fuzzy.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Name, Text, Query, Value string
		Similarity               float64
		Diff                     *string
	}
	if err := json.Unmarshal(data, &rows); err != nil || len(rows) != 8 {
		t.Fatalf("oracle: %d rows, %v", len(rows), err)
	}
	for _, row := range rows {
		t.Run(row.Name, func(t *testing.T) {
			g, root := directoryGrant(t, "edit_block")
			seed(t, root, "file.txt", row.Text)
			path := filepath.Join(root, "file.txt")
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := g.EditBlock(t.Context(), "file.txt", row.Query, "never write this", nil)
			checkEditedFile(t, path, []byte(row.Text), before, true)
			pct := int(math.Round(row.Similarity * 100))
			want := fmt.Sprintf("Search content not found in file.txt. The closest match was \"%s\" with only %d%% similarity, which is below the 70%% threshold.", row.Value, pct)
			if row.Diff != nil {
				want = fmt.Sprintf("Exact match not found, but found a similar text with %d%% similarity:\n\nDifferences:\n%s\n\nTo replace this text, use the exact text found in the file.", pct, *row.Diff)
			}
			if err != nil || got != (dcgrant.EditResult{Text: want}) {
				t.Fatalf("got %+v %v, want %q", got, err, want)
			}
			t.Logf("DC score %g, Go unchanged: %q", row.Similarity, got.Text)
		})
	}
}

func TestEditFuzzyLimits(t *testing.T) {
	g, root := directoryGrant(t, "edit_block")
	for _, tc := range []struct{ name, input, query string }{
		{"text", strings.Repeat("x", 1<<20+1), "xyz"},
		{"query", "hello", strings.Repeat("z", 4097)},
		{"work", strings.Repeat("x", 4000), strings.Repeat("y", 2048)},
	} {
		seed(t, root, tc.name, tc.input)
		path := filepath.Join(root, tc.name)
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := g.EditBlock(t.Context(), tc.name, tc.query, "never write", nil)
		if !errors.Is(err, localfs.ErrFileLimit) || got != (dcgrant.EditResult{}) {
			t.Fatalf("%s: %+v, %v", tc.name, got, err)
		}
		checkEditedFile(t, path, []byte(tc.input), before, true)
	}
}
