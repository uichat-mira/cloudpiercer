package dcgrant

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// An append-only row log and a fixed-width disk index. Keep result data in
// the already excluded provider state directory, never in a grant's tree.
// Both files are accessed only under the owning searchStore lock.
type searchRows struct {
	dir         string
	data, index *os.File
	count       int
	end         int64
}

func newSearchRows(stateDir string) (*searchRows, error) {
	dir, err := os.MkdirTemp(stateDir, "search-")
	if err != nil {
		return nil, err
	}
	r := &searchRows{dir: dir}
	r.data, err = os.OpenFile(filepath.Join(dir, "rows"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err == nil {
		r.index, err = os.OpenFile(filepath.Join(dir, "index"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	}
	if err != nil {
		return nil, errors.Join(err, r.close())
	}
	return r, nil
}

func (r *searchRows) append(row SearchRow) error {
	b, err := json.Marshal(row)
	if err != nil {
		return err
	}
	// Publish only after the entire data record and its index entry exist.
	if n, err := r.data.WriteAt(b, r.end); err != nil || n != len(b) {
		return errors.Join(err, io.ErrShortWrite)
	}
	var record [16]byte
	binary.LittleEndian.PutUint64(record[:8], uint64(r.end))
	binary.LittleEndian.PutUint64(record[8:], uint64(len(b)))
	if n, err := r.index.WriteAt(record[:], int64(r.count)*16); err != nil || n != len(record) {
		return errors.Join(err, io.ErrShortWrite)
	}
	r.end += int64(len(b))
	r.count++
	return nil
}

func (r *searchRows) page(start, end int) ([]SearchRow, error) {
	var rows []SearchRow
	if r.data == nil {
		data, err := os.Open(filepath.Join(r.dir, "rows"))
		if err != nil {
			return nil, err
		}
		defer data.Close()
		index, err := os.Open(filepath.Join(r.dir, "index"))
		if err != nil {
			return nil, err
		}
		defer index.Close()
		copy := *r
		copy.data = data
		copy.index = index
		return copy.page(start, end)
	}
	// Leave room for JSON escaping and the MCP transport's 4 MiB frame.
	// An oversized caller-requested page must be retried with a smaller
	// length; the entire result set is retained, not silently truncated.
	budget := 512 << 10
	for i := start; i < end; i++ {
		var record [16]byte
		if _, err := r.index.ReadAt(record[:], int64(i)*16); err != nil {
			return nil, err
		}
		size := binary.LittleEndian.Uint64(record[8:])
		if size > uint64(budget) {
			return nil, ErrSearchPageLimit
		}
		b := make([]byte, int(size))
		if _, err := r.data.ReadAt(b, int64(binary.LittleEndian.Uint64(record[:8]))); err != nil {
			return nil, err
		}
		var row SearchRow
		if err := json.Unmarshal(b, &row); err != nil {
			return nil, err
		}
		rows = append(rows, row)
		budget -= len(b)
	}
	return rows, nil
}

var ErrSearchPageLimit = errors.New("search page exceeds response budget; request a smaller page")

func (r *searchRows) seal() error {
	var err error
	if r.data != nil {
		err = errors.Join(err, r.data.Close())
		r.data = nil
	}
	if r.index != nil {
		err = errors.Join(err, r.index.Close())
		r.index = nil
	}
	return err
}
func (r *searchRows) close() error { return errors.Join(r.seal(), os.RemoveAll(r.dir)) }
