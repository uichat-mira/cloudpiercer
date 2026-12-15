package dcgrant

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSearchRowsPublicationFailure(t *testing.T) {
	rows, err := newSearchRows(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.close()
	first := SearchRow{Type: "content", File: "test.txt", Line: 1, Match: "first"}
	if err := rows.append(first); err != nil {
		t.Fatal(err)
	}
	end := rows.end
	if err := rows.index.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rows.append(SearchRow{Type: "content", File: "test.txt", Line: 2, Match: "second"}); err == nil {
		t.Fatal("failed index write was published")
	}
	if rows.count != 1 || rows.end != end {
		t.Fatal("failed write changed published boundary")
	}
	rows.index, err = os.OpenFile(filepath.Join(rows.dir, "index"), os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	got, err := rows.page(0, 1)
	if err != nil || len(got) != 1 || got[0] != first {
		t.Fatalf("retained prefix: %+v, %v", got, err)
	}
}
