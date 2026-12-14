package localfs

import (
	"encoding/binary"
	"strings"
)

// FILE_STREAM_INFO contains two DWORDs followed by two LARGE_INTEGERs
// and a UTF-16 stream name. A nonzero next offset means more streams.
func onlyDefaultStream(buf []byte) bool {
	const name = ":\x00:\x00$\x00D\x00A\x00T\x00A\x00"
	return len(buf) >= 24+len(name) && binary.LittleEndian.Uint32(buf) == 0 &&
		binary.LittleEndian.Uint32(buf[4:]) == uint32(len(name)) && string(buf[24:24+len(name)]) == name
}

// ordinaryWindowsPath accepts local drive-absolute or relative spellings.
// It only screens syntax. filepath.Rel, IsLocal and os.Root still decide
// which grant and which object (if any) a request can reach.
func ordinaryWindowsPath(name string) bool {
	sep := func(b byte) bool { return b == '/' || b == '\\' }
	if name == "" || sep(name[0]) {
		// No current-drive, UNC, extended or device namespaces.
		return false
	}
	if len(name) >= 2 && name[1] == ':' {
		letter := name[0] | 0x20
		if letter < 'a' || letter > 'z' || len(name) < 3 || !sep(name[2]) {
			return false
		}
		name = name[3:]
	}
	// A colon within a component selects a stream. Trailing spaces and
	// dots can name another entry after Windows normalization.
	for len(name) > 0 {
		i := strings.IndexAny(name, "/\\")
		if i < 0 {
			i = len(name)
		}
		part := name[:i]
		if part != "." && part != ".." && (strings.HasSuffix(part, " ") ||
			strings.HasSuffix(part, ".") || strings.ContainsAny(part, "\x00:\"<>|?*")) {
			return false
		}
		name = name[min(i+1, len(name)):]
	}
	return true
}
