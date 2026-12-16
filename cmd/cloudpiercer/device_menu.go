package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

func interactive(in, out bool, terminal string) bool { return in && out && terminal != "dumb" }

func nativeWelcome(ctx context.Context) error {
	if !interactive(term.IsTerminal(os.Stdin.Fd()), term.IsTerminal(os.Stdout.Fd()), os.Getenv("TERM")) {
		return nativeCLI(ctx, "help", nil)
	}
	action, err := chooseAction(ctx)
	if err != nil {
		return err
	}
	switch action {
	case "quit":
		return nil
	case "update":
		stop := context.AfterFunc(ctx, func() { _ = os.Stdin.Close() })
		defer stop()
		input := bufio.NewScanner(os.Stdin)
		var args []string
		fmt.Println("更新穿云 GO · 从发布页获取版本和校验值，留空取消")
		for _, prompt := range []string{"版本标签 (device-v…)", "channels.json SHA-256"} {
			fmt.Print(prompt + " › ")
			if !input.Scan() || strings.TrimSpace(input.Text()) == "" {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return input.Err()
			}
			args = append(args, strings.TrimSpace(input.Text()))
		}
		return releaseUpdate(ctx, []string{"-tag", args[0], "-pin", args[1]})
	default:
		return nativeCLI(ctx, action, nil)
	}
}

var menuActions = []struct{ command, label string }{
	{"status", "查看状态"},
	{"login", "登录配对"},
	{"start", "启动服务"},
	{"stop", "停止服务"},
	{"restart", "重启服务"},
	{"update", "更新版本"},
	{"help", "命令帮助"},
}

type deviceMenu struct {
	name, state, uptime, memory string
	selected                    int
}

func (m *deviceMenu) key(key string) string {
	switch key {
	case "up", "k":
		m.selected = (m.selected + len(menuActions) - 1) % len(menuActions)
	case "down", "j":
		m.selected = (m.selected + 1) % len(menuActions)
	case "enter":
		return menuActions[m.selected].command
	case "q", "esc", "ctrl+c":
		return "quit"
	}
	return ""
}

func residentMemory(ctx context.Context, pid int) string {
	if pid <= 0 {
		return "—"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	id := strconv.Itoa(pid)
	var cmd *exec.Cmd
	scale := int64(1024)
	if runtime.GOOS == "windows" {
		shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		cmd = exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-Command", "(Get-Process -Id "+id+").WorkingSet64")
		scale = 1
	} else {
		cmd = exec.CommandContext(ctx, "/bin/ps", "-p", id, "-o", "rss=")
	}
	data, err := cmd.Output()
	n, parseErr := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil || parseErr != nil || n <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f MiB", float64(n*scale)/(1<<20))
}

func (m *deviceMenu) refresh(ctx context.Context) {
	m.state, m.uptime, m.memory = "配置不可用", "—", "—"
	root, err := defaultDeviceRoot()
	if err != nil {
		return
	}
	if _, err = os.Lstat(root); os.IsNotExist(err) {
		m.state = "未配对"
		return
	}
	if _, err = nativeCLIConfig(root); err != nil {
		return
	}
	pair := filepath.Join(root, "pair")
	if checkPrivatePair(pair) != nil {
		return
	}
	if _, err = loadPaired(pair); err != nil {
		return
	}
	v, reason := readConnection(pair)
	now := time.Now()
	switch {
	case reason == notRunning:
		m.state = "已停止"
		return
	case reason != "" || !v.fresh(now):
		m.state = "连接未知"
		return
	case v.Connected:
		m.state = "在线"
	default:
		m.state = "未连接"
	}
	if v.Started.IsZero() || v.Started.After(v.Observed) || v.PID <= 0 {
		return
	}
	m.uptime = now.Sub(v.Started).Truncate(time.Second).String()
	m.memory = residentMemory(ctx, v.PID)
}

func (m deviceMenu) view(w, h int, color bool) string {
	accent, dim, reset := "", "", ""
	if color {
		accent, dim, reset = "\x1b[1;96m", "\x1b[90m", "\x1b[0m"
	}
	var lines []string
	line := func(style, s string) { lines = append(lines, style+ansi.Truncate(s, max(0, w-1), "")+reset) }
	if h >= 18 && w >= 48 {
		line(accent, "    _________      穿云 GO")
		line(accent, "   / ___/ __ \\     Cloudpiercer")
		line(accent, "  / /__/ ____/     "+runtime.GOOS+" / "+runtime.GOARCH)
		line(accent, "  \\___/_/")
		line("", "")
	} else if h >= 12 {
		line(accent, "  穿云 GO  /  Cloudpiercer")
	}
	line("", "  "+m.state+"  ·  "+m.name)
	if h >= 12 {
		if w < 42 {
			line(dim, "  "+m.uptime+" · "+m.memory)
		} else {
			line(dim, "  运行 "+m.uptime+"    内存 "+m.memory)
		}
	}
	if h >= 16 {
		line("", "")
	}
	rows := min(len(menuActions), max(1, h-len(lines)-1))
	start := max(0, m.selected-rows+1)
	for i := start; i < start+rows; i++ {
		a := menuActions[i]
		label := a.label + "    " + a.command
		if i == m.selected {
			line(accent, "  › "+label)
		} else {
			line("", "    "+label)
		}
	}
	if h >= 18 {
		line("", "")
	}
	if w < 44 {
		line(dim, "  ↑↓  Enter  q 退出")
	} else {
		line(dim, "  ↑↓ 选择   Enter 执行   r 刷新   q 退出")
	}
	return strings.Join(lines[:min(len(lines), max(0, h))], "\r\n")
}

func chooseAction(ctx context.Context) (string, error) {
	host, _ := os.Hostname()
	m := deviceMenu{name: strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, host)}
	m.refresh(ctx)
	if m.state == "未配对" {
		m.selected = 1
	}
	t := uv.DefaultConsole()
	if _, err := t.MakeRaw(); err != nil {
		return "", err
	}
	defer t.Restore()
	// Release the keyboard before login or update reads its first line.
	input, err := uv.NewCancelReader(os.Stdin)
	if err != nil {
		return "", err
	}
	defer input.Close()
	events := make(chan uv.Event)
	reader := uv.NewTerminalReader(input, os.Getenv("TERM"))
	var readErr error
	go func() { readErr = reader.StreamEvents(ctx, events); close(events) }()
	defer func() {
		input.Cancel()
		for range events {
		}
	}()
	resize := make(chan os.Signal, 1)
	uv.NotifyWinch(resize)
	defer signal.Stop(resize)
	fmt.Print("\x1b[?1049h\x1b[?25l")
	defer fmt.Print("\x1b[0m\x1b[?25h\x1b[?1049l")
	w, h, err := t.GetSize()
	if err != nil {
		return "", err
	}
	if w <= 0 || h <= 0 {
		w, h = 80, 24
	}
	draw := func() { fmt.Print("\x1b[H\x1b[2J", m.view(w, h, os.Getenv("NO_COLOR") == "")) }
	draw()
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-resize:
			if cols, rows, err := t.GetSize(); err == nil {
				w, h = cols, rows
				draw()
			}
		case ev, ok := <-events:
			if !ok {
				return "quit", readErr
			}
			switch e := ev.(type) {
			case uv.WindowSizeEvent:
				w, h = e.Width, e.Height
			case uv.KeyPressEvent:
				k := e.Keystroke()
				if action := m.key(k); action != "" {
					return action, nil
				}
				if k == "r" {
					m.refresh(ctx)
				}
			default:
				continue
			}
			draw()
		}
	}
}
