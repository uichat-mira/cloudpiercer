package dcgrant_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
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

// Adapt DC v0.3.5 test/test-allowed-directories-symlink.js: both the
// configured link and its real directory identify the granted workspace.
func TestConfiguredUnixRootAlias(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows directory aliases are covered by TestAuthorizedJunction")
	}
	f := newGrantFixture(t)
	workspace := filepath.Join(f.base, "workspace")
	alias := filepath.Join(f.base, "granted")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "input.txt"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	f.cfg.Tools = []string{"read_file", "write_file"}
	g, err := f.prepare(t, alias)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	for _, p := range []string{filepath.Join(alias, "input.txt"), filepath.Join(workspace, "input.txt"), "input.txt"} {
		if text, err := g.ReadFile(t.Context(), p, 0, nil); err != nil || !strings.HasSuffix(text, "\n\noriginal") {
			t.Fatalf("configured alias read %q: %q, %v", p, text, err)
		}
	}
	if _, err := g.WriteFile(t.Context(), filepath.Join(alias, "new.txt"), "new", nil); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(workspace, "new.txt")); err != nil || string(got) != "new" {
		t.Fatal(string(got), err)
	}
	// The original granted object must not change when its alias is retargeted.
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(f.base, "archive")
	if err := os.WriteFile(filepath.Join(outside, "input.txt"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, alias); err != nil {
		t.Fatal(err)
	}
	got, err := g.ReadFile(t.Context(), filepath.Join(alias, "input.txt"), 0, nil)
	if err != nil || !strings.HasSuffix(got, "\n\noriginal") {
		t.Fatalf("retargeted alias no longer addresses pinned object: %q, %v", got, err)
	}
}

// Adapt DC v0.3.5 test/test-symlink-security.js with disposable fixtures:
// a grant must not authorize a sibling directory through an interior link.
func TestUnixLinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows junctions are covered by TestWindowsJunctionBoundaries")
	}
	f := newGrantFixture(t)
	workspace := filepath.Join(f.base, "workspace")
	outside := filepath.Join(f.base, "archive")
	secret := filepath.Join(outside, "outside.txt")
	if err := os.WriteFile(secret, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, link := range []struct{ name, target string }{
		{"relative-dir", "../archive"},
		{"absolute-dir", outside},
		{"relative-file", "../archive/outside.txt"},
		{"absolute-file", secret},
	} {
		if err := os.Symlink(link.target, filepath.Join(workspace, link.name)); err != nil {
			t.Fatal(err)
		}
	}
	protectedAlias := filepath.Join(f.base, "protected-alias")
	if err := os.Symlink(filepath.Dir(f.credential), protectedAlias); err != nil {
		t.Fatal(err)
	}
	f.cfg.Tools = []string{"read_file", "write_file"}
	if g, err := f.prepare(t, protectedAlias); err == nil || g != nil {
		if g != nil {
			g.Close()
		}
		t.Fatal("credential directory granted through an alias")
	}
	g, err := f.prepare(t, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	for _, name := range []string{"relative-dir/outside.txt", "absolute-dir/outside.txt", "relative-file", "absolute-file", "../archive/outside.txt", secret} {
		if got, err := g.ReadFile(t.Context(), name, 0, nil); err == nil || got != "" {
			t.Fatalf("read outside grant %q: %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"relative-dir/new.txt", "absolute-dir/new.txt", "../archive/new.txt"} {
		if got, err := g.WriteFile(t.Context(), name, "unexpected", nil); err == nil || got != "" {
			t.Fatalf("created outside grant %q: %q, %v", name, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("unexpected new entry", err)
	}
	if got, err := os.ReadFile(secret); err != nil || string(got) != "outside" {
		t.Fatal("outside file changed", string(got), err)
	}
}

func TestNativeParentGrant(t *testing.T) {
	f := newGrantFixture(t)
	f.cfg.Entry, f.cfg.Node = "", ""
	f.cfg.Tools = dc.NativeGrantTools(false)
	note := filepath.Join(f.base, "note")
	if err := os.WriteFile(note, []byte("allowed"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{f.base, filepath.VolumeName(f.base) + string(os.PathSeparator)} {
		t.Run(dir, func(t *testing.T) {
			g, err := f.prepare(t, dir)
			if err != nil {
				t.Fatal(err)
			}
			defer g.Close()
			if data, err := g.Files.ReadRegular(t.Context(), note, 100); err != nil || string(data) != "allowed" {
				t.Fatal(err)
			}
			for _, name := range []string{f.config, f.credential, filepath.Join(f.cfg.StateDir, "home")} {
				if _, err := g.Files.Open(name); !errors.Is(err, fs.ErrPermission) {
					t.Fatalf("opened private path %s: %v", name, err)
				}
			}
			if runtime.GOOS != "windows" {
				alias := filepath.Join(f.base, "alias")
				if err := os.Symlink(f.credential, alias); err != nil {
					t.Fatal(err)
				}
				defer os.Remove(alias)
				if _, err := g.Files.Open(alias); !errors.Is(err, fs.ErrPermission) {
					t.Fatal("alias", err)
				}
			}
		})
	}
}
