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

// Each row occupies 21 cells, roughly square with a 2:1 terminal font.
var menuMark = [...]string{
	"╭───────────────────╮",
	"│         ●         │",
	"│  ●───╮╭─┴─╮╭───●  │",
	"│    ╭─┴╯   ╰┴─╮    │",
	"│    █▀▀▀▀ █▀▀▀█    │",
	"│ ●──█     █▄▄▄█──● │",
	"│    ▀▀▀▀▀ █        │",
	"│    ╰─┬╮   ╭┬─╯    │",
	"│  ●───╯╰─┬─╯╰───●  │",
	"│         ●         │",
	"╰───────────────────╯",
}

func menuBuild() string {
	revision, modified := buildIdentity()
	if revision == "unknown" {
		return "Native Beta"
	}
	label := "build " + revision[:min(len(revision), 7)]
	if modified == "true" {
		label += "+"
	}
	return label
}

func (m deviceMenu) view(w, h int, color bool) string {
	var cyan, muted, green, selected, reset, blue string
	if color {
		cyan, muted, green = "\x1b[1;96m", "\x1b[38;5;110m", "\x1b[92m"
		selected, reset, blue = "\x1b[48;5;23;97m", "\x1b[0m", "\x1b[38;5;117m"
	}
	width := min(72, max(0, w-1))
	var lines []string
	line := func(s string) { lines = append(lines, ansi.Truncate(s, width, "")+reset) }
	rule := func() { line(muted + strings.Repeat("─", width)) }
	if h >= len(menuMark)+13 && w >= 48 {
		platform := runtime.GOOS
		if platform == "darwin" {
			platform = "macOS"
		} else if platform == "windows" {
			platform = "Windows"
		} else if platform == "linux" {
			platform = "Linux"
		}
		system := platform + " / " + runtime.GOARCH
		titles := [len(menuMark)]string{}
		if width >= 70 {
			titles[1] = "█▀▀▀▀▀ █      █▀▀▀▀█ █    █ █▀▀▀▀▄"
			titles[2] = "█      █      █    █ █    █ █    █"
			titles[3] = "▀▀▀▀▀▀ ▀▀▀▀▀▀ ▀▀▀▀▀▀ ▀▀▀▀▀▀ ▀▀▀▀▀▀"
			titles[5] = "█▀▀█ ▀█▀ █▀▀▀ █▀▀█ █▀▀▀ █▀▀▀ █▀▀█   " + cyan + "█▀▀▀ █▀▀█"
			titles[6] = "█▀▀▀  █  █▀▀  █▀█▄ █    █▀▀  █▀█▄   " + cyan + "█ ▀█ █  █"
			titles[7] = "▀    ▀▀▀ ▀▀▀▀ ▀  ▀ ▀▀▀▀ ▀▀▀▀ ▀  ▀   " + cyan + "▀▀▀▀ ▀▀▀▀"
			titles[9] = muted + menuBuild() + "   ·   " + system
		} else {
			titles[3] = "CLOUD PIERCER " + cyan + "GO"
			titles[5] = muted + menuBuild()
			titles[6] = muted + system
		}
		for i, row := range menuMark {
			var b strings.Builder
			for col, r := range []rune(row) {
				style := blue
				switch {
				case i == 0 || i == len(menuMark)-1 || col == 0 || col == 20 || r == '█' || r == '▀' || r == '▄':
					style = reset
				case r == '●' || r == '│' || (i == 2 || i == 8) && (col <= 7 || col >= 13) || r == '─' && (col < 5 || col > 15):
					style = cyan
				}
				if r != ' ' {
					b.WriteString(style)
				}
				b.WriteRune(r)
			}
			line(" " + b.String() + reset + "   " + titles[i])
		}
		rule()
	} else if h >= 12 {
		line("  CLOUD PIERCER " + cyan + "GO")
	}
	status := muted
	if m.state == "在线" {
		status = green
	}
	if h >= 3 {
		line(" " + status + "● " + m.state + reset + "    " + m.name)
	}
	if h >= 12 {
		if width < 38 {
			line(" " + m.uptime + "  " + m.memory)
		} else {
			line(" 运行  " + m.uptime + "    内存  " + m.memory)
		}
	}
	if h >= 13 {
		rule()
	}
	rows := min(len(menuActions), max(1, h-len(lines)-1))
	start := max(0, m.selected-rows+1)
	gap := strings.Repeat(" ", max(2, min(9, width-27)))
	for i := start; i < start+rows; i++ {
		a := menuActions[i]
		if i == m.selected {
			label := " › " + a.label + gap + a.command
			line(selected + label + strings.Repeat(" ", max(0, width-ansi.StringWidth(label))))
		} else {
			line("   " + a.label + gap + muted + a.command)
		}
	}
	if len(lines)+2 <= h {
		rule()
	}
	if len(lines) < h {
		if width < 40 {
			line(" " + cyan + "↑↓  Enter  q" + reset + " 退出")
		} else {
			line(" " + cyan + "↑↓" + reset + " 选择   " + cyan + "Enter" + reset + " 执行   " + cyan + "r" + reset + " 刷新   " + cyan + "q" + reset + " 退出")
		}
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
