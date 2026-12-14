package dcgrant_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Replay handler text directly. The operations have no protocol envelope.
// Recreate the synthetic workspace as in docs/evidence/rel016/oracle.sh.
func TestDirectoryOracle(t *testing.T) {
	g, root := directoryGrant(t, "create_directory", "list_directory", "get_file_info")
	f, err := os.Open("../../../docs/evidence/rel016/linux.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	decoder := json.NewDecoder(f)
	for i := 1; ; i++ {
		var row struct {
			Handler string
			Args    struct {
				Path  string
				Depth *float64
			}
			Result struct {
				Content []struct{ Type, Text string }
				IsError *bool
			}
		}
		if err := decoder.Decode(&row); err == io.EOF {
			if i != 15 {
				t.Fatalf("replayed %d of 14", i-1)
			}
			return
		} else if err != nil {
			t.Fatal(err)
		}
		if len(row.Result.Content) != 1 || row.Result.Content[0].Type != "text" {
			t.Fatalf("unexpected content at %d", i)
		}
		want := row.Result.Content[0].Text
		if i == 3 {
			for _, name := range []string{"plain.txt", "nested/a.txt", "nested/leaf/b.txt"} {
				if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
		if i == 11 {
			for _, name := range []string{"somedir", "icons.png"} {
				p := filepath.Join(root, name)
				if err := os.Mkdir(p, 0700); err != nil {
					t.Fatal(err)
				}
				stamp := time.Date(2026, 1, 2, 3, 4, 5, 678000000, time.UTC)
				if err := os.Chtimes(p, stamp.Add(-time.Hour), stamp); err != nil {
					t.Fatal(err)
				}
			}
		}
		var got string
		var callErr error
		switch row.Handler {
		case "handleCreateDirectory":
			got, callErr = g.CreateDirectory(t.Context(), row.Args.Path)
		case "handleListDirectory":
			got, callErr = g.ListDirectory(t.Context(), row.Args.Path, row.Args.Depth)
		case "handleGetFileInfo":
			got, callErr = g.GetFileInfo(t.Context(), row.Args.Path)
			if callErr == nil {
				// Substitute only the two fields specific to the new inode.
				path := filepath.Join(root, row.Args.Path)
				var size int64
				birth := "null"
				if runtime.GOOS == "android" {
					info, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					size = info.Size()
				} else {
					var stat unix.Statx_t
					if err := unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_SIZE|unix.STATX_BTIME, &stat); err != nil {
						t.Fatal(err)
					}
					size = int64(stat.Size)
					if stat.Mask&unix.STATX_BTIME != 0 {
						birth = time.Unix(stat.Btime.Sec, int64(stat.Btime.Nsec)).UTC().Format(`"2006-01-02T15:04:05.000Z"`)
					}
				}
				lines := strings.Split(want, "\n")
				if len(lines) != 8 || !strings.HasPrefix(lines[0], "size: ") || !strings.HasPrefix(lines[1], "created: ") {
					t.Fatalf("bad metadata in row %d", i)
				}
				lines[0] = fmt.Sprintf("size: %d", size)
				lines[1] = "created: " + birth
				want = strings.Join(lines, "\n")
			}
		default:
			t.Fatalf("unknown handler %q", row.Handler)
		}
		if row.Result.IsError != nil {
			code := fs.ErrNotExist
			if strings.HasPrefix(want, "Error: EEXIST:") {
				code = fs.ErrExist
			} else if !strings.HasPrefix(want, "Error: ENOENT:") {
				t.Fatalf("unknown error: %q", want)
			}
			if !*row.Result.IsError || !errors.Is(callErr, code) || got != "" {
				t.Fatalf("row %d: %q %v, want %v", i, got, callErr, code)
			}
		} else if callErr != nil || got != want {
			t.Fatalf("row %d: %q %v, want %q", i, got, callErr, want)
		}
	}
}
