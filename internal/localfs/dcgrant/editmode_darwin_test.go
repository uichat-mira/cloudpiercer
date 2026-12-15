package dcgrant_test

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestEditModeDarwin(t *testing.T) {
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
			if out, err := exec.Command("chmod", "+a", "everyone allow read", path).CombinedOutput(); err != nil {
				t.Fatalf("ACL fixture: %s %v", out, err)
			}
			stamp := time.Now().Add(-time.Hour).Truncate(time.Second)
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			acl := func() string {
				out, err := exec.Command("ls", "-le", path).CombinedOutput()
				if err != nil {
					t.Fatal(err)
				}
				_, s, _ := strings.Cut(string(out), "\n")
				if !strings.Contains(s, "everyone allow read") {
					t.Fatalf("missing ACL: %q", s)
				}
				return s
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			expectedACL := acl()
			for _, query := range []string{"hello", "hello hallo"} {
				got, err := g.EditBlock(t.Context(), "input.txt", query, "never", nil)
				if err != nil || got.Replacements != 0 || got.Text == "" {
					t.Fatalf("read-only refusal: %+v %v", got, err)
				}
				checkEditedFile(t, path, []byte("hello hello"), before, true)
				if acl() != expectedACL {
					t.Fatal("refusal changed ACL")
				}
			}
			got, err := g.EditBlock(t.Context(), "input.txt", "hello", "world", new(2.0))
			if err != nil || got.Replacements != 2 {
				t.Fatalf("edit: %+v %v", got, err)
			}
			checkEditedFile(t, path, []byte("world world"), nil, false)
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			a, b := before.Sys().(*syscall.Stat_t), after.Sys().(*syscall.Stat_t)
			if after.Mode() != mode || a.Uid != b.Uid || a.Gid != b.Gid || os.SameFile(before, after) || !after.ModTime().After(stamp) {
				t.Fatalf("metadata after replacement: %v", after)
			}
			if acl() != expectedACL {
				t.Fatal("edit changed ACL")
			}
			buf := make([]byte, 64)
			n, err := unix.Getxattr(path, "user.rel017", buf)
			if err != nil || string(buf[:max(0, n)]) != "marker" {
				t.Fatalf("xattr changed: %v", err)
			}
			t.Logf("mode %04o, owner/group, ACL, xattr retained, content replaced", mode)
		})
	}
}
