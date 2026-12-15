package dcgrant_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

func TestEditModeLinux(t *testing.T) {
	for _, mode := range []fs.FileMode{0600, 0640, 0644, 0664, 0700, 0755} {
		t.Run(fmt.Sprintf("%04o", mode), func(t *testing.T) {
			g, root := directoryGrant(t, "edit_block")
			seed(t, root, "input.txt", "hello hello")
			path := filepath.Join(root, "input.txt")
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			if err := unix.Setxattr(path, "user.rel017", []byte("marker"), 0); err != nil {
				t.Fatal(err)
			}
			// Linux POSIX ACL xattr v2, with a named user and explicit mask.
			// The kernel verifies these bytes and reflects the mask in st_mode.
			acl := make([]byte, 4+5*8)
			binary.LittleEndian.PutUint32(acl, 2)
			for i, row := range [][3]uint32{
				{1, uint32(mode>>6) & 7, ^uint32(0)},
				{2, 4, uint32(os.Getuid() + 1)},
				{4, uint32(mode>>3) & 7, ^uint32(0)},
				{16, uint32(mode>>3) & 7, ^uint32(0)},
				{32, uint32(mode) & 7, ^uint32(0)},
			} {
				off := 4 + i*8
				binary.LittleEndian.PutUint16(acl[off:], uint16(row[0]))
				binary.LittleEndian.PutUint16(acl[off+2:], uint16(row[1]))
				binary.LittleEndian.PutUint32(acl[off+4:], row[2])
			}
			if err := unix.Setxattr(path, "system.posix_acl_access", acl, 0); err != nil {
				t.Fatal(err)
			}
			assertAttrs := func() {
				t.Helper()
				for key, want := range map[string][]byte{"user.rel017": []byte("marker"), "system.posix_acl_access": acl} {
					buf := make([]byte, 256)
					n, e := unix.Getxattr(path, key, buf)
					if e != nil || !bytes.Equal(buf[:max(n, 0)], want) {
						t.Fatalf("%s: %x %v, want %x", key, buf[:max(n, 0)], e, want)
					}
				}
			}
			assertAttrs()
			before, err := os.Stat(path)
			if err != nil || before.Mode() != mode {
				t.Fatalf("setup: %v %v", before, err)
			}
			for _, query := range []string{"hello", "hello hallo"} {
				got, err := g.EditBlock(t.Context(), "input.txt", query, "never", nil)
				if err != nil || got.Replacements != 0 || got.Text == "" {
					t.Fatalf("refusal: %+v %v", got, err)
				}
				checkEditedFile(t, path, []byte("hello hello"), before, true)
				assertAttrs()
			}
			got, err := g.EditBlock(t.Context(), "input.txt", "hello", "world", new(2.0))
			if err != nil || got.Replacements != 2 || !strings.HasSuffix(got.Text, "world world") {
				t.Fatalf("edit: %+v %v", got, err)
			}
			checkEditedFile(t, path, []byte("world world"), nil, false)
			after, err := os.Stat(path)
			if err != nil || after.Mode() != mode || os.SameFile(before, after) {
				t.Fatalf("replacement: %v %v", after, err)
			}
			a, b := before.Sys().(*syscall.Stat_t), after.Sys().(*syscall.Stat_t)
			if a.Uid != b.Uid || a.Gid != b.Gid {
				t.Fatal("ownership changed")
			}
			assertAttrs()
			t.Logf("mode %04o, owner/group, POSIX ACL and xattr retained; refusal and fuzzy advice retained original", before.Mode())
		})
	}
}

func TestEditModeUnsupportedMetadata(t *testing.T) {
	for _, name := range []string{"hardlink", "setuid"} {
		t.Run(name, func(t *testing.T) {
			g, root := directoryGrant(t, "edit_block")
			seed(t, root, "file.txt", "old")
			path := filepath.Join(root, "file.txt")
			if err := os.Chmod(path, 0644); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "hardlink":
				if err := os.Link(path, filepath.Join(root, "second.txt")); err != nil {
					t.Fatal(err)
				}
			case "setuid":
				if err := os.Chmod(path, 0644|fs.ModeSetuid); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := g.EditBlock(t.Context(), "file.txt", "old", "new", nil)
			if err == nil || got != (dcgrant.EditResult{}) {
				t.Fatalf("accepted %s: %+v %v", name, got, err)
			}
			checkEditedFile(t, path, []byte("old"), before, true)
			t.Logf("rejected %s, unchanged: %v", name, err)
		})
	}
}
