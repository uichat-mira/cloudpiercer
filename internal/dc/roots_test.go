package dc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckedDirectory(t *testing.T) {
	name, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(name)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, tc := range []struct {
		label, path string
		want        error
	}{
		{"same object", name, nil},
		{"different object", t.TempDir(), fs.ErrPermission},
	} {
		t.Run(tc.label, func(t *testing.T) {
			info, err := os.Lstat(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := checkedDirectory(root, info)
			if !errors.Is(err, tc.want) {
				t.Fatalf("checkedDirectory = %v, want %v", err, tc.want)
			}
			if tc.want == nil && !os.SameFile(got, info) {
				t.Fatal("validated identity differs from the granted directory")
			}
			if tc.want != nil && got != nil {
				t.Fatal("returned identity for unapproved directory")
			}
		})
	}
}

// Exercise the target-name validation used by the opt-in junction loader
// with ordinary directory handles. No Windows filesystem behavior is assumed.
func TestValidateTargetsKeepsConfiguredNames(t *testing.T) {
	target, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(target)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	fixture := filepath.Join(target, "fixture.txt")
	if err := os.WriteFile(fixture, nil, 0600); err != nil {
		t.Fatal(err)
	}
	name := t.TempDir()
	entry := entryFixture(t, nil)
	cfg := Config{Entry: entry, Node: entry, StateDir: t.TempDir(), AllowedDirectories: []string{name}, Tools: []string{"read_file"}}
	if err := validateTargets(cfg, []*os.Root{root}); err != nil {
		t.Fatal(err)
	}
	cfg.WorkingDirectory = name
	if err := validatePinnedWorkingDirectory(&cfg, []*os.Root{root}, []string{name}); err != nil || cfg.WorkingDirectory != target {
		t.Fatalf("configured cwd must resolve through its pinned target: %q %v", cfg.WorkingDirectory, err)
	}
	cfg.WorkingDirectory = t.TempDir()
	if err := validatePinnedWorkingDirectory(&cfg, []*os.Root{root}, []string{name}); err == nil {
		t.Fatal("working directory outside the pinned grant accepted")
	}
	if err := validateTargets(cfg, []*os.Root{root}, fixture); err == nil {
		t.Fatal("protected target accepted")
	}
	if len(cfg.AllowedDirectories) != 1 || cfg.AllowedDirectories[0] != name {
		t.Fatal("configured name overwritten")
	}
}
