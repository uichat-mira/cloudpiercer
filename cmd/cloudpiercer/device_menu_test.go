package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestMenuEntry(t *testing.T) {
	if !interactive(true, true, "") || interactive(true, false, "") || interactive(false, true, "") || interactive(true, true, "dumb") {
		t.Fatal("interactive terminals only")
	}
}

func TestMenuKeys(t *testing.T) {
	var m deviceMenu
	for _, cmd := range []string{"status", "login", "start", "stop", "restart", "update", "help"} {
		if got := m.key("enter"); got != cmd {
			t.Fatal(got, cmd)
		}
		m.key("down")
	}
	m.key("up")
	if m.key("enter") != "help" {
		t.Fatal("wrap")
	}
	for _, key := range []string{"esc", "q", "ctrl+c"} {
		if m.key(key) != "quit" {
			t.Fatal(key)
		}
	}
}

func TestMenuLayout(t *testing.T) {
	m := deviceMenu{name: "工作机" + strings.Repeat("a", 100), state: "未配对"}
	for _, size := range [][2]int{{80, 24}, {35, 12}, {25, 6}} {
		out := m.view(size[0], size[1], false)
		lines := strings.Split(out, "\r\n")
		if len(lines) > size[1] || strings.Contains(out, "\x1b") || !strings.Contains(out, "状态") {
			t.Fatal(out)
		}
		for _, l := range lines {
			if ansi.StringWidth(l) >= size[0] {
				t.Fatal(l)
			}
		}
	}
}

func TestMenuObservation(t *testing.T) {
	pair := t.TempDir()
	lock, err := lockPairedDevice(pair)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	observe := connectionObserver(pair)
	observe(true)
	v, _ := readConnection(pair)
	if v.PID != os.Getpid() || v.Started.IsZero() || !v.fresh(time.Now()) || v.fresh(time.Now().Add(2*time.Minute)) || v.fresh(v.Observed.Add(-time.Second)) {
		t.Fatal(v)
	}
	if rss := residentMemory(context.Background(), v.PID); !strings.Contains(rss, "MiB") {
		t.Fatal(rss)
	}
}
