//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeCLIUserPath(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Native CLI's path")
	profiles, line, err := cliShellProfiles(home, "/bin/bash", "", "", root)
	if err != nil || len(profiles) != 2 {
		t.Fatal(profiles, err)
	}
	for _, profile := range profiles {
		if err := os.WriteFile(profile, []byte("# user profile\n"), 0600); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := appendCLIProfile(profile, line); err != nil {
				t.Fatal(err)
			}
		}
		data, err := os.ReadFile(profile)
		if err != nil || !strings.HasPrefix(string(data), "# user profile\n") || strings.Count(string(data), line) != 1 {
			t.Fatal(string(data), err)
		}
	}
	cmd := exec.Command("/bin/sh", "-c", line+"\n"+line+"\nprintf '%s' \"$PATH\"")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "/usr/bin:/bin:"+root {
		t.Fatal(string(out), err)
	}
}
