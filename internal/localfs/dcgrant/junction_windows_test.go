package dcgrant_test

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
	"golang.org/x/sys/windows"
)

// Build an NTFS directory junction only between entries in this test's
// disposable tree. No shell, symlink privilege or external helper.
func (f grantFixture) junction(t *testing.T, link, target string) string {
	t.Helper()
	if !filepath.IsLocal(link) || !filepath.IsLocal(target) {
		t.Fatal("fixture entries must be relative")
	}
	dst := filepath.Join(f.base, target)
	path := filepath.Join(f.base, link)
	if len(filepath.VolumeName(dst)) != 2 {
		t.Fatal("test requires a temporary directory on a local drive")
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)

	// MountPointReparseBuffer uses byte offsets relative to PathBuffer.
	// Both names are NUL terminated, with lengths excluding the terminators.
	ntName, err := windows.UTF16FromString("\\??\\" + dst)
	if err != nil {
		t.Fatal(err)
	}
	printName, err := windows.UTF16FromString(dst)
	if err != nil {
		t.Fatal(err)
	}
	size := 16 + 2*(len(ntName)+len(printName))
	if size > windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE {
		t.Fatal("fixture name too long")
	}
	b := make([]byte, 16, size)
	le := binary.LittleEndian
	le.PutUint32(b, windows.IO_REPARSE_TAG_MOUNT_POINT)
	le.PutUint16(b[4:], uint16(size-8))
	le.PutUint16(b[10:], uint16(2*(len(ntName)-1)))
	le.PutUint16(b[12:], uint16(2*len(ntName)))
	le.PutUint16(b[14:], uint16(2*(len(printName)-1)))
	for _, unit := range append(ntName, printName...) {
		b = le.AppendUint16(b, unit)
	}
	var n uint32
	if err := windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &b[0], uint32(len(b)), nil, 0, &n, nil); err != nil {
		t.Fatalf("temporary volume must support directory junctions: %v", err)
	}
	return path
}

func TestAuthorizedJunction(t *testing.T) {
	fixture := newGrantFixture(t)
	fixture.cfg.Tools = []string{"read_file", "create_directory", "write_file", "start_search"}
	junction := fixture.junction(t, "granted", "workspace")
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
	text, err := g.ReadFile(t.Context(), "input.txt", 0, nil)
	if err != nil || !strings.HasSuffix(text, "\n\n"+content) {
		t.Fatalf("read %q, %v", text, err)
	}
	if _, err := g.CreateDirectory(t.Context(), "notes"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.WriteFile(t.Context(), "notes\\单行.txt", "demo", nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notes/单行.txt", filepath.Join(target, "notes", "单行.txt"), filepath.Join(junction, "notes", "单行.txt")} {
		got, err := g.ReadFile(t.Context(), name, 0, nil)
		if err != nil || !strings.HasSuffix(got, "\n\ndemo") {
			t.Fatal(got, err)
		}
	}
	names, err := g.SearchFileNames(t.Context(), junction, localfs.FileQuery{Pattern: "*.txt"})
	if err != nil || !slices.Equal(names, []string{"input.txt", "notes/单行.txt"}) {
		t.Fatal(names, err)
	}
	// A separately selected cwd under the configured alias must resolve to
	// the same pinned directory object, not be rejected as a foreign root.
	fixture.cfg.WorkingDirectory = filepath.Join(junction, "notes")
	other, err := fixture.prepare(t, junction)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	got, err := other.ReadFile(t.Context(), "单行.txt", 0, nil)
	if err != nil || !strings.HasSuffix(got, "\n\ndemo") {
		t.Fatal(got, err)
	}
}

func TestWindowsJunctionBoundaries(t *testing.T) {
	f := newGrantFixture(t)
	f.cfg.Tools = []string{"read_file", "write_file", "start_search", "get_file_info", "edit_block"}
	workspace := filepath.Join(f.base, "workspace")
	archive := filepath.Join(f.base, "archive")
	seed(t, workspace, "local.txt", "sample")
	seed(t, archive, "outside.txt", "sample")
	f.junction(t, "workspace/reference", "archive")
	protected := f.junction(t, "protected", "credentials")
	if g, err := f.prepare(t, protected); err == nil || g != nil {
		if g != nil {
			g.Close()
		}
		t.Fatal("published a grant containing a protected fixture")
	}
	g, err := f.prepare(t, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ctx := t.Context()
	const child = "reference/outside.txt"
	if got, err := g.ReadFile(ctx, child, 0, nil); err == nil || got != "" {
		t.Fatal("unexpected child read", got, err)
	}
	if got, err := g.GetFileInfo(ctx, child); err == nil || got != "" {
		t.Fatal("unexpected child metadata", got, err)
	}
	if got, err := g.WriteFile(ctx, "reference/new.txt", "fixture", nil); err == nil || got != "" {
		t.Fatal("unexpected child creation", got, err)
	}
	if got, err := g.EditBlock(ctx, child, "sample", "updated", nil); err == nil || got.Replacements != 0 {
		t.Fatal("unexpected child edit", got, err)
	}
	if _, err := os.Stat(filepath.Join(archive, "new.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("destination was created", err)
	}
	if got, err := os.ReadFile(filepath.Join(archive, "outside.txt")); err != nil || string(got) != "sample" {
		t.Fatal("outside fixture changed", err)
	}
	names, err := g.SearchFileNames(ctx, ".", localfs.FileQuery{Pattern: "*.txt"})
	if err != nil || !slices.Equal(names, []string{"local.txt"}) {
		t.Fatal(names, err)
	}
	found, err := g.SearchText(ctx, ".", localfs.TextQuery{Pattern: "sample", IncludeHidden: true})
	if err != nil || found.TotalMatches != 1 || len(found.Rows) != 1 || found.Rows[0].File != "local.txt" {
		t.Fatal(found, err)
	}
}

// The same DC in-root directory-link behavior on NTFS, without relying
// on file symlink privilege.
func TestWindowsLinksWithinGrant(t *testing.T) {
	f := newGrantFixture(t)
	workspace := filepath.Join(f.base, "workspace")
	f.cfg.Tools = []string{"read_file", "write_file", "create_directory", "get_file_info"}
	if err := os.Mkdir(filepath.Join(workspace, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	seed(t, workspace, "sub/note.txt", "sample")
	f.junction(t, "workspace/reference", "workspace/sub")
	g, err := f.prepare(t, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ctx := t.Context()
	if got, err := g.ReadFile(ctx, "reference/note.txt", 0, nil); err != nil || !strings.HasSuffix(got, "\n\nsample") {
		t.Fatal(got, err)
	}
	if got, err := g.GetFileInfo(ctx, "reference/note.txt"); err != nil || !strings.Contains(got, "isFile: true") {
		t.Fatal(got, err)
	}
	if _, err := g.CreateDirectory(ctx, "reference/child"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.WriteFile(ctx, "reference/new.txt", "new", nil); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(workspace, "sub", "new.txt")); err != nil || string(got) != "new" {
		t.Fatal(string(got), err)
	}
}

// Move the NTFS directory link as an entry, including between granted roots.
func TestWindowsMoveJunctionEntry(t *testing.T) {
	f := newGrantFixture(t)
	root, archive := filepath.Join(f.base, "workspace"), filepath.Join(f.base, "archive")
	f.cfg.Tools = []string{"move_file"}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	seed(t, root, "sub/note.txt", "unchanged")
	f.junction(t, "workspace/reference", "workspace/sub")
	g, err := f.prepare(t, root, archive)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	dest := filepath.Join(archive, "moved")
	if _, err := g.MoveFile(t.Context(), "reference", dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "reference")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "note.txt")); err != nil || string(got) != "unchanged" {
		t.Fatal(got, err)
	}
	if info, err := os.Lstat(dest); err != nil || info.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
		t.Fatal(info, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "sub", "note.txt")); err != nil || string(got) != "unchanged" {
		t.Fatal(got, err)
	}
}
