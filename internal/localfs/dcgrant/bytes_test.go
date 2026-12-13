//go:build linux || darwin || windows

package dcgrant_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

func TestBytesExplicit(t *testing.T) {
	g, root := directoryGrant(t, "read_file", "write_file")
	rows := fileCases(t, "bytes", 2)
	if rows[0].Result.IsError != nil || !strings.HasPrefix(rows[0].Result.Content[0].Text, "Cannot read binary file as text:") || rows[1].Result.IsError == nil || !*rows[1].Result.IsError {
		t.Fatal("unexpected upstream binary baseline")
	}
	const sample = "\x00\xff\r\n"
	const encoded = "AP8NCg=="
	for _, row := range rows {
		if *row.State["sample.bin"] != encoded {
			t.Fatal(row.State)
		}
	}
	seed(t, root, "sample.bin", sample)
	if text, err := g.ReadFile(t.Context(), "sample.bin", 0, nil); err == nil || text != "" {
		t.Fatal(text, err)
	}
	if _, err := g.WriteFile(t.Context(), "sample.bin", encoded, new("rewrite")); err == nil {
		t.Fatal("overwrote binary as text")
	}
	got, err := g.ReadBase64(t.Context(), "sample.bin")
	if err != nil || got.Data != encoded || got.Size != 4 {
		t.Fatal(got, err)
	}
	if _, err := g.WriteFile(t.Context(), "plain.bin", encoded, nil); err != nil {
		t.Fatal(err)
	}
	checkState(t, root, fileCase{State: map[string]*string{"plain.bin": new(encoded), "sample.bin": new(sample)}})
	if n, err := g.ReplaceBase64(t.Context(), "plain.bin", encoded); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	checkState(t, root, fileCase{State: map[string]*string{"plain.bin": new(sample)}})
}

func TestBytesLimits(t *testing.T) {
	g, root := directoryGrant(t, "read_file", "write_file")
	const limit = 1 << 20
	for _, size := range []int{0, 1, 2, 3, limit - 1, limit, 0, limit} {
		data := bytes.Repeat([]byte{0xff}, size)
		encoded := base64.StdEncoding.EncodeToString(data)
		n, err := g.ReplaceBase64(t.Context(), "sample", encoded)
		if err != nil || n != size {
			t.Fatalf("write %d: %d %v", size, n, err)
		}
		raw, err := os.ReadFile(filepath.Join(root, "sample"))
		if err != nil || !bytes.Equal(raw, data) {
			t.Fatalf("file %d: %v", size, err)
		}
		got, err := g.ReadBase64(t.Context(), "sample")
		if err != nil || got.Size != size || got.Data != encoded {
			t.Fatalf("read %d: %d %v", size, got.Size, err)
		}
	}
	seed(t, root, "oversize", strings.Repeat("x", limit+1))
	if got, err := g.ReadBase64(t.Context(), "oversize"); !errors.Is(err, localfs.ErrFileLimit) || got.Size != 0 || got.Data != "" {
		t.Fatalf("oversize: %d %v", got.Size, err)
	}
}

func TestBytesRejected(t *testing.T) {
	g, root := directoryGrant(t, "write_file")
	seed(t, root, "existing", "unchanged")
	for _, in := range []string{"a", "AA", "AA=", "AA===", "AA=A", "=AAA", "-_8=", "!!!!", "AB==", "AAB=", "AA==\r\n\r\n", "AA==    ", base64.StdEncoding.EncodeToString(make([]byte, (1<<20)+1)), strings.Repeat("A", 1398108)} {
		for _, name := range []string{"existing", "missing"} {
			if n, err := g.ReplaceBase64(t.Context(), name, in); err == nil || n != 0 {
				t.Fatalf("accepted %d chars", len(in))
			}
			checkState(t, root, fileCase{State: map[string]*string{"existing": new("unchanged"), "missing": nil}})
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := g.ReplaceBase64(ctx, "existing", "AA=="); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	readOnly, _ := directoryGrant(t, "read_file")
	if _, err := readOnly.ReplaceBase64(t.Context(), "new", "AA=="); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := g.ReadBase64(t.Context(), "existing"); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if _, err := g.ReplaceBase64(t.Context(), filepath.Join(outside, "new"), "AA=="); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := readOnly.ReadBase64(t.Context(), outside); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := g.ReplaceBase64(t.Context(), ".", "AA=="); err == nil {
		t.Fatal("accepted directory")
	}
	checkState(t, root, fileCase{State: map[string]*string{"existing": new("unchanged")}})
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}
