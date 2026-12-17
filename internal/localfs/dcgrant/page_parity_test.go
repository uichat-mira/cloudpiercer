package dcgrant

import (
	"strings"
	"testing"
)

func TestSearchPageLargeRows(t *testing.T) {
	rows, err := newSearchRows(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.close()
	line := strings.Repeat("a", 512<<10)
	for _, s := range []string{line, "tail"} {
		if err := rows.append(SearchRow{Match: s}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := rows.page(0, 2)
	if err != nil || len(got) != 2 || got[0].Match != line || got[1].Match != "tail" {
		t.Fatal(len(got), err)
	}
}
