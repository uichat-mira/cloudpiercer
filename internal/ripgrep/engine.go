// Package ripgrep embeds the exact upstream DC search executable, without
// a dependency on Node, npm, the host's PATH, or a shell.
package ripgrep

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Engine borrows a private, leased grant directory. Its owner must wait for
// active calls before removing the directory.
type Engine struct {
	path string
}

func Open(dir string) (*Engine, error) {
	if len(payload) == 0 {
		return nil, errors.ErrUnsupported
	}
	z, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	name := "rg"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(f, z)
	err = errors.Join(err, f.Close())
	if err != nil {
		return nil, errors.Join(err, os.Remove(path))
	}
	return &Engine{path: path}, nil
}

func (e *Engine) Command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, e.path, append([]string{"--no-config"}, args...)...)
	// Do not use ambient cwd; the engine searches only explicit inputs.
	cmd.Dir = filepath.Dir(e.path)
	return cmd
}

// No matches (exit 1) is a successful search. Any other error is explicit.
func ExitError(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil
	}
	return err
}

// Validate compiles the actual Rust regex against empty stdin. Do not use
// regexp.Compile: Go RE2 rejects or misinterprets valid Rust regex syntax.
func (e *Engine) Validate(ctx context.Context, args ...string) error {
	cmd := e.Command(ctx, args...)
	if err := ExitError(cmd.Run()); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 2 {
			return fs.ErrInvalid
		}
		return err
	}
	return nil
}

func (e *Engine) TempFile() (*os.File, error) {
	return os.CreateTemp(filepath.Dir(e.path), "rg-output-")
}
