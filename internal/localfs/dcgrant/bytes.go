//go:build linux || darwin || windows

package dcgrant

import (
	"context"
	"encoding/base64"
	"io/fs"
	"strings"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

// MaxByteFile is the REL-014 raw limit for one explicit byte operation.
// Neither text method selects this mode based on a name or payload.
const MaxByteFile = 1 << 20

type Base64File struct {
	Data string
	Size int // raw byte count
}

// ReadBase64 explicitly opts into a complete local byte read.
func (g *Grant) ReadBase64(ctx context.Context, path string) (Base64File, error) {
	if err := g.authorize(ctx, "read_file", path); err != nil {
		return Base64File{}, err
	}
	data, err := g.Files.ReadRegular(ctx, path, MaxByteFile)
	if err != nil {
		return Base64File{}, localError(err)
	}
	if err := ctx.Err(); err != nil {
		return Base64File{}, err
	}
	return Base64File{Data: base64.StdEncoding.EncodeToString(data), Size: len(data)}, nil
}

// ReplaceBase64 explicitly replaces the entire file. There is no append or
// automatic fallback to text. The success count is in raw bytes.
func (g *Grant) ReplaceBase64(ctx context.Context, path, encoded string) (int, error) {
	if err := g.authorize(ctx, "write_file", path); err != nil {
		return 0, err
	}
	if len(encoded) > base64.StdEncoding.EncodedLen(MaxByteFile) {
		return 0, localfs.ErrFileLimit
	}
	// Strict checks trailing bits, but Go still ignores CR/LF. Only the
	// standard padded alphabet with no whitespace is valid in this mode.
	if len(encoded)%4 != 0 || strings.ContainsAny(encoded, "\r\n") {
		return 0, fs.ErrInvalid
	}
	size := base64.StdEncoding.DecodedLen(len(encoded))
	if strings.HasSuffix(encoded, "==") {
		size -= 2
	} else if strings.HasSuffix(encoded, "=") {
		size--
	}
	if size > MaxByteFile {
		return 0, localfs.ErrFileLimit
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) != size {
		return 0, fs.ErrInvalid
	}
	err = g.Files.UpdateRegular(ctx, path, 0, func(fs.FileInfo, []byte) ([]byte, error) { return data, nil })
	if err != nil {
		return 0, localError(err)
	}
	return len(data), nil
}
