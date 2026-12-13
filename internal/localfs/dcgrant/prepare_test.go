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

type grantFixture struct {
	base, home, config, credential string
	cfg                            dc.Config
}

func newGrantFixture(t *testing.T) grantFixture {
	t.Helper()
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

	// Inert installation metadata for the real managed grant validator.
	dir("workspace")
	dir("archive")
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
	return grantFixture{base: base, home: home, config: config, credential: credential, cfg: cfg}
}

func (f grantFixture) prepare(t *testing.T, roots ...string) (*dcgrant.Grant, error) {
	t.Helper()
	f.cfg.AllowedDirectories = roots
	data, err := json.Marshal(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.config, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return dcgrant.Prepare(f.config, f.home, f.credential)
}

func TestPrepare(t *testing.T) {
	fixture := newGrantFixture(t)
	workspace := filepath.Join(fixture.base, "workspace")
	archive := filepath.Join(fixture.base, "archive")
	for _, tc := range []struct{ label, protected string }{
		{"configuration", filepath.Dir(fixture.config)},
		{"device credential", filepath.Dir(fixture.credential)},
		{"provider state", fixture.cfg.StateDir},
		{"inside provider state", fixture.home},
		{"provider install", filepath.Join(fixture.base, "package")},
		{"node executable", filepath.Dir(fixture.cfg.Node)},
	} {
		t.Run(tc.label, func(t *testing.T) {
			g, err := fixture.prepare(t, workspace, tc.protected)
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
		names := []string{workspace, archive}
		g, err := fixture.prepare(t, names...)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(g.Tools, fixture.cfg.Tools) {
			t.Errorf("tools = %v, want %v", g.Tools, fixture.cfg.Tools)
		}
		for _, name := range names {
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
		for _, name := range names {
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
