// Package dcgrant binds localfs to the existing managed DC grant without
// starting a provider. Only this adapter needs the phase-one DC package.
package dcgrant

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

// Grant owns one generation's roots. The caller must still authorize the
// requested tool against Tools before using Files. A path grants no tool.
type Grant struct {
	Files *localfs.Roots
	Tools []string
	dirs  []*os.Root
}

// Prepare takes the trusted config path, private provider home and the same
// protected paths as dc.Load (including the device certificate, key and CA).
// dc.Load alone decides config, credential, state and executable exclusions.
// Keep the local configuration and directory layout stable during setup.
func Prepare(configPath, home string, protected ...string) (*Grant, error) {
	cfg, err := dc.Load(configPath, protected...)
	if err != nil {
		return nil, err
	}
	g := &Grant{Tools: cfg.Tools}
	for _, name := range cfg.AllowedDirectories {
		dir, err := os.OpenRoot(name)
		if err != nil {
			return nil, errors.Join(err, g.Close())
		}
		g.dirs = append(g.dirs, dir)
		if err := checkBinding(dir); err != nil {
			return nil, errors.Join(err, g.Close())
		}
	}
	g.Files, err = localfs.New(g.dirs, home)
	if err != nil {
		return nil, errors.Join(err, g.Close())
	}
	return g, nil
}

// OpenRoot follows links in its own argument. Reject an observed change of
// canonical name or object at binding time. These snapshot checks cannot
// make grant validation and directory acquisition one atomic OS operation.
func checkBinding(dir *os.Root) error {
	bound, err := dir.Stat(".")
	if err != nil {
		return err
	}
	name, err := filepath.EvalSymlinks(dir.Name())
	if err != nil {
		return err
	}
	current, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if name != dir.Name() || !os.SameFile(bound, current) {
		return fs.ErrPermission
	}
	return nil
}

// Close releases every root after callers finish. Files already returned
// by Open or CreateNew have independent lifetimes and must be closed by users.
func (g *Grant) Close() error {
	var err error
	for _, dir := range g.dirs {
		err = errors.Join(err, dir.Close())
	}
	return err
}
