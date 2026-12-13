package dcgrant_test

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Run on Windows with a junction-capable local temporary volume:
// go test -count=1 -v ./internal/localfs/dcgrant -run ^TestAuthorizedJunction$
func TestAuthorizedJunction(t *testing.T) {
	fixture := newGrantFixture(t)
	// Grant the junction itself as the workspace. The shell receives only
	// fixed fixture names, and /d disables cmd's AutoRun hooks.
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "granted", "workspace")
	cmd.Dir = fixture.base
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("creating temporary junction: %v (%s)", err, output)
	}
	junction := filepath.Join(fixture.base, "granted")
	target := filepath.Join(fixture.base, "workspace")
	// EvalSymlinks may retain the junction name. Compare the directory
	// objects reached through the fixture and the actual grant instead.
	want, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	viaJunction, err := os.Stat(junction)
	if err != nil {
		t.Fatal(err)
	}
	if !want.IsDir() || !os.SameFile(viaJunction, want) {
		t.Fatal("junction does not identify the fixture workspace")
	}
	const content = "authorized workspace"
	if err := os.WriteFile(filepath.Join(target, "input.txt"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := fixture.prepare(t, junction)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	dir, err := g.Files.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	bound, err := dir.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if !bound.IsDir() || !os.SameFile(bound, want) {
		t.Fatal("grant does not identify the fixture workspace")
	}
	f, err := g.Files.Open("input.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := io.ReadAll(f)
	if err != nil || string(got) != content {
		t.Fatalf("read %q, %v, want %q", got, err, content)
	}
}
