package localprocess

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// This opt-in compares the native stdio path to the Node spawn/UTF-8
// primitives used by the pinned DC v0.3.5 terminal-manager.ts. It is not a
// substitute for executing the upstream tool-level test suite.
func TestWindowsLegacyEncodingDifferential(t *testing.T) {
	if os.Getenv("CP_DC_ORACLE") != "1" {
		t.Skip("set CP_DC_ORACLE=1 and CP_DC_NODE for the Node stdio oracle")
	}
	node := os.Getenv("CP_DC_NODE")
	if node == "" {
		t.Fatal("set CP_DC_NODE")
	}
	s := windowsSessions(t)
	script := "[Console]::WriteLine('cp:'+ [Console]::OutputEncoding.CodePage); [Console]::WriteLine([string][char]0x6668+[char]0x5149); [Console]::Error.WriteLine('err:'+([string][char]0x6668+[char]0x5149)); exit 7"
	cases := []struct{ name, shell, command string }{
		{"powershell-default", "", script},
		{"powershell-utf8", "", consoleUTF8 + script},
		{"cmd-default", "cmd.exe", "chcp & echo ascii & exit /b 7"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			opt := ShellOptions{Shell: c.shell, Command: c.command, Dir: t.TempDir(), Env: os.Environ()}
			cmd, _, err := shellCommand(opt)
			if err != nil {
				t.Fatal(err)
			}
			args, err := json.Marshal(cmd.Args[1:])
			if err != nil {
				t.Fatal(err)
			}
			const js = "const {spawn}=require('child_process');const a=JSON.parse(process.argv[2]);const p=spawn(process.argv[1],a,{windowsHide:true,windowsVerbatimArguments:process.argv[3]==='true',env:{...process.env,TERM:'xterm-256color'}});let out='',err='';p.stdout.setEncoding('utf8').on('data',s=>out+=s);p.stderr.setEncoding('utf8').on('data',s=>err+=s);p.on('close',code=>console.log(JSON.stringify({out,err,code})));p.on('error',e=>{console.error(e);process.exitCode=1})"
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			verbatim := "false"
			if c.shell == "cmd.exe" {
				verbatim = "true"
			}
			baseline := exec.CommandContext(ctx, node, "-e", js, cmd.Path, string(args), verbatim)
			baseline.Dir = opt.Dir
			raw, err := baseline.Output()
			if err != nil {
				t.Fatal(err)
			}
			var dc struct {
				Out, Err string
				Code     int
			}
			if err := json.Unmarshal(raw, &dc); err != nil {
				t.Fatal(err, string(raw))
			}
			started, err := s.Launch(ctx, opt, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			p, err := s.Get(started.PID)
			if err != nil {
				t.Fatal(err)
			}
			result, err := p.Wait(ctx)
			if err != nil || !result.CodeKnown || result.Code != 7 || dc.Code != 7 {
				t.Fatal(result, err, dc)
			}
			page, err := p.Read(-100, nil)
			if err != nil || page.Exit == nil {
				t.Fatal(page, err)
			}
			lines := func(text string) []string {
				var out []string
				for _, line := range strings.Split(text, "\n") {
					line = strings.TrimSuffix(line, "\r")
					if line != "" {
						out = append(out, line)
					}
				}
				slices.Sort(out)
				return out
			}
			want, got := lines(dc.Out+dc.Err), lines(strings.Join(page.Lines, "\n"))
			if !slices.Equal(want, got) {
				t.Fatalf("Node=%+q native=%+q", want, got)
			}
			t.Logf("Node=%+q native=%+q exit=%d", want, got, result.Code)
		})
	}
}
