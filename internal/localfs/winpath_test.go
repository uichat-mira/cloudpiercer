package localfs

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

// Pure syntax cases run without opening a Windows path or contacting a share.
func TestOrdinaryWindowsPath(t *testing.T) {
	for _, name := range []string{".", "..", "notes.txt", "dir\\.\\sub/笔记.txt", "c:/workspace/folder/a.txt", "D:\\work\\.hidden", "files/a b.txt", "~/file"} {
		if !ordinaryWindowsPath(name) {
			t.Errorf("rejected ordinary spelling %q", name)
		}
	}
	for _, name := range []string{"", "C:", "C:relative.txt", "/current", "\\current", "//fixture/share/file", "1:/x",
		"folder/extra:part", "ambiguous.\\name", "ambiguous /a", "NUL\x00", "*.txt", "a?b"} {
		if ordinaryWindowsPath(name) {
			t.Errorf("accepted ambiguous spelling %q", name)
		}
	}
}

func TestDefaultStreamMetadata(t *testing.T) {
	var b [64]byte
	for i, ch := range utf16.Encode([]rune("::$DATA")) {
		binary.LittleEndian.PutUint16(b[24+i*2:], ch)
	}
	binary.LittleEndian.PutUint32(b[4:], 14)
	if !onlyDefaultStream(b[:]) {
		t.Fatal("default stream rejected")
	}
	for _, n := range []int{0, 4, 23, 37} {
		if onlyDefaultStream(b[:n]) {
			t.Errorf("short buffer %d accepted", n)
		}
	}
	for _, i := range []int{0, 4, 24} {
		changed := b
		changed[i]++
		if onlyDefaultStream(changed[:]) {
			t.Errorf("unexpected stream metadata at %d", i)
		}
	}
}
