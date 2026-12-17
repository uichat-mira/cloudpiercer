// Package dcgrant binds localfs to the existing managed DC grant without
// starting a provider. Only this adapter needs the phase-one DC package.
package dcgrant

import (
	"errors"
	"os"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

// Grant owns one generation's roots. The caller must still authorize the
// requested tool against Tools before using Files. A path grants no tool.
type Grant struct {
	Files         *localfs.Roots
	Tools         []string
	HostExecution bool
	ExecutionDir  string
	ExecutionEnv  []string
	dirs          []*os.Root
	searches      *searchStore
}

// Prepare takes the trusted config path, private provider home and the same
// protected paths as dc.Load (including the device certificate, key and CA).
// dc.LoadWithRoots applies those exclusions while holding the same handles
// that Files will borrow. Keep protected names and mounts stable during setup.
func Prepare(configPath, home string, protected ...string) (*Grant, error) {
	cfg, dirs, err := dc.LoadWithRoots(configPath, protected...)
	if err != nil {
		return nil, err
	}
	return prepare(cfg, dirs, home, append(protected, configPath)...)
}

// PrepareDevice uses the launching OS user's home. Only the phase-one
// Node provider needs a fake home for its private configuration and history.
func PrepareDevice(configPath string, protected ...string) (*Grant, error) {
	cfg, dirs, err := dc.LoadWithRoots(configPath, protected...)
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		for _, dir := range dirs {
			err = errors.Join(err, dir.Close())
		}
		return nil, err
	}
	return prepare(cfg, dirs, home, append(protected, configPath)...)
}

func prepare(cfg dc.Config, dirs []*os.Root, home string, protected ...string) (*Grant, error) {
	g := &Grant{Tools: cfg.Tools, dirs: dirs, HostExecution: cfg.AllowHostExecution}
	if cfg.AllowHostExecution {
		g.ExecutionDir = cfg.WorkingDirectory
		g.ExecutionEnv = cfg.ExecutionEnvironment(home)
	}
	var err error
	g.searches = &searchStore{
		owner:     g,
		stateDir:  cfg.StateDir,
		running:   make(map[string]*runningSearch),
		snapshots: make(map[string]*searchSnapshot),
	}
	g.Files, err = localfs.NewAt(g.dirs, home, cfg.WorkingDirectory, cfg.AllowedDirectories...)
	if err == nil && cfg.Entry == "" {
		err = g.Files.Protect(append(protected, cfg.StateDir)...)
	}
	if err != nil {
		return nil, errors.Join(err, g.Close())
	}
	return g, nil
}

// Close cancels and joins session scans before releasing the roots. Other
// callers must finish first. Files returned by Open or CreateNew have
// independent lifetimes and must be closed by users.
func (g *Grant) Close() error {
	var err error
	if g.searches != nil {
		if g.searches.owner != g {
			return os.ErrPermission
		}
		err = g.searches.close()
	}
	for _, dir := range g.dirs {
		err = errors.Join(err, dir.Close())
	}
	return err
}
