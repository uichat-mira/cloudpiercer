//go:build ignore

// Standalone REL-018 spike; not the production provider.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed rg.bin
var payload []byte

func main() {
	if err := probe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func probe() error {
	tmp, err := os.MkdirTemp("", "cp-rg-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	name := "rg"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(tmp, name)
	if err := os.WriteFile(bin, payload, 0700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run := func(input *os.File, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, bin, append([]string{"--no-config"}, args...)...)
		cmd.Dir = tmp
		cmd.Stdin = input
		b, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("rg %v: %w", args, err)
		}
		return b, nil
	}
	version, err := run(nil, "--version")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(version), "ripgrep 15.0.0 ") {
		return fmt.Errorf("unexpected rg version %s", version)
	}
	fmt.Printf("%s\nembedded_rg_bytes=%d\n", strings.SplitN(string(version), "\n", 2)[0], len(payload))
	work := filepath.Join(tmp, "fixture")
	if err := os.Mkdir(work, 0700); err != nil {
		return err
	}
	for n, data := range map[string][]byte{
		"digits.txt": []byte("٢\n"),
		"utf16.txt":  {0xff, 0xfe, 0x62, 0x06, 0x0a, 0x00},
		"skip.txt":   []byte("٢\n"),
		".rgignore":  []byte("skip.txt\n"),
	} {
		if err := os.WriteFile(filepath.Join(work, n), data, 0600); err != nil {
			return err
		}
	}
	// The directory probe demonstrates native ignore semantics. It does
	// not assert path authorization: the fixture is entirely disposable.
	out, err := run(nil, "--files", work)
	if err != nil {
		return err
	}
	var files []string
	for _, line := range strings.Fields(string(out)) {
		files = append(files, filepath.Base(line))
	}
	if len(files) != 2 || !strings.Contains(string(out), "digits.txt") || !strings.Contains(string(out), "utf16.txt") {
		return fmt.Errorf("unexpected files %q", files)
	}
	fmt.Printf("native_ignore_files=%v\n", files)
	root, err := os.OpenRoot(work)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, file := range []string{"digits.txt", "utf16.txt"} {
		f, err := root.Open(file)
		if err != nil {
			return err
		}
		// The child gets an already-open file on stdin, not a host path.
		out, err := run(f, "--json", "--line-number", "--", "\\d+", "-")
		f.Close()
		if err != nil {
			return err
		}
		var found []string
		for _, line := range bytes.Split(out, []byte{'\n'}) {
			if len(line) == 0 {
				continue
			}
			var event struct {
				Type string
				Data struct {
					Submatches []struct{ Match struct{ Text string } }
				}
			}
			if err := json.Unmarshal(line, &event); err != nil {
				return err
			}
			if event.Type == "match" {
				for _, m := range event.Data.Submatches {
					found = append(found, m.Match.Text)
				}
			}
		}
		if len(found) != 1 || found[0] != "٢" {
			return fmt.Errorf("%s: unexpected matches %q", file, found)
		}
		fmt.Printf("pinned_stdin_%s=%q\n", file, found)
	}
	fmt.Println("RG_EMBED_PROBE_OK")
	return nil
}
