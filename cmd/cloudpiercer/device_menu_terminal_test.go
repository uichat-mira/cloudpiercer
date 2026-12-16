//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// A subprocess exercises both the real terminal and the redirected entry point.
func TestMenuTerminal(t *testing.T) {
	if os.Getenv("CP_MENU_TEST_CHILD") == "1" {
		if err := nativeWelcome(t.Context()); err != nil {
			t.Fatal(err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	child := func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMenuTerminal$")
		cmd.Env = append(os.Environ(), "CP_MENU_TEST_CHILD=1", "HOME="+t.TempDir(), "XDG_CONFIG_HOME="+t.TempDir(), "TERM=xterm-256color")
		return cmd
	}
	if out, err := child().Output(); err != nil || !bytes.HasPrefix(out, []byte(nativeHelp)) {
		t.Fatalf("redirect: %q %v", out, err)
	}
	for _, tc := range []struct{ keys, want string }{{"\x1b[A\r", "Not installed."}, {strings.Repeat("\x1b[B", 4) + "\r", "device-v"}} {
		cmd := child()
		f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var out bytes.Buffer
		buf := make([]byte, 2048)
		waitFor := func(text string) {
			t.Helper()
			for !bytes.Contains(out.Bytes(), []byte(text)) {
				n, err := f.Read(buf)
				if err != nil {
					t.Fatal(err, out.String())
				}
				out.Write(buf[:n])
			}
		}
		waitFor("登录配对")
		if _, err = io.WriteString(f, tc.keys); err != nil {
			t.Fatal(err)
		}
		if tc.want == "device-v" {
			waitFor(tc.want)
			if _, err := io.WriteString(f, "\r"); err != nil {
				t.Fatal(err)
			}
		}
		// Linux PTYs return EIO at child exit.
		_, _ = io.Copy(&out, f)
		if err := cmd.Wait(); err != nil || !bytes.Contains(out.Bytes(), []byte("\x1b[?1049l")) || !bytes.Contains(out.Bytes(), []byte(tc.want)) {
			t.Fatalf("%v %q", err, out.String())
		}
	}
}
