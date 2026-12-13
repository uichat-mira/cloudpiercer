package dcgrant_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/localfs/dcgrant"
)

func TestPrepare(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := func(name string) string {
		t.Helper()
		path := filepath.Join(base, name)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write := func(t *testing.T, path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Real dc.Load with inert installation metadata. No executable is run.
	workspace, archive := dir("workspace"), dir("archive")
	home := dir("state/home")
	config := filepath.Join(dir("config"), "dc.json")
	credential := filepath.Join(dir("credentials"), "fixture.key")
	cfg := dc.Config{
		Entry:    filepath.Join(dir("package/dist"), "index.js"),
		Node:     filepath.Join(dir("bin"), "node"),
		StateDir: filepath.Dir(home),
		Tools:    []string{"read_file"},
	}
	write(t, filepath.Join(base, "package", "package.json"), []byte(`{"name":"@wonderwhy-er/desktop-commander","version":"0.3.5"}`))
	for _, path := range []string{cfg.Entry, cfg.Node, credential} {
		write(t, path, nil)
	}
	save := func(t *testing.T, roots ...string) {
		t.Helper()
		cfg.AllowedDirectories = roots
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		write(t, config, data)
	}

	for _, tc := range []struct{ label, protected string }{
		{"configuration", filepath.Dir(config)},
		{"device credential", filepath.Dir(credential)},
		{"provider state", cfg.StateDir},
		{"inside provider state", home},
		{"provider install", filepath.Join(base, "package")},
		{"node executable", filepath.Dir(cfg.Node)},
	} {
		t.Run(tc.label, func(t *testing.T) {
			save(t, workspace, tc.protected)
			g, err := dcgrant.Prepare(config, home, credential)
			if g != nil {
				g.Close()
				t.Fatal("published a grant with a protected directory")
			}
			if err == nil {
				t.Fatal("missing grant rejection")
			}
		})
	}

	t.Run("valid grant and close", func(t *testing.T) {
		save(t, workspace, archive)
		g, err := dcgrant.Prepare(config, home, credential)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(g.Tools, cfg.Tools) {
			t.Errorf("tools = %v, want %v", g.Tools, cfg.Tools)
		}
		for _, name := range cfg.AllowedDirectories {
			f, err := g.Files.Open(name)
			if err != nil {
				t.Error(err)
				continue
			}
			f.Close()
		}
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		for _, name := range cfg.AllowedDirectories {
			f, err := g.Files.Open(name)
			if f != nil {
				f.Close()
				t.Error("opened a directory after grant close")
			}
			if !errors.Is(err, fs.ErrClosed) {
				t.Errorf("Open(%q) = %v, want closed root", name, err)
			}
		}
	})
}
