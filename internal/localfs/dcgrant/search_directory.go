package dcgrant

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/uichat-mira/cloudpiercer/internal/ripgrep"
)

// Each grant leases its own cache directory. OS file locks disappear on
// process death, so another grant can reclaim only abandoned generations,
// never another active grant's rows.
type searchDirectory struct {
	path, cache string
	lease       *flock.Flock
}

func cacheLock(path string) *flock.Flock {
	return flock.New(path, flock.SetFlag(os.O_CREATE|os.O_RDWR))
}

func openSearchDirectory(ctx context.Context, state string) (*searchDirectory, error) {
	cache := filepath.Join(state, "search-cache")
	if err := os.MkdirAll(cache, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(cache)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fs.ErrInvalid
	}
	global := cacheLock(filepath.Join(cache, ".lock"))
	ok, err := global.TryLockContext(ctx, 10*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, context.Canceled
	}
	defer global.Close()
	entries, err := os.ReadDir(cache)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "generation-") {
			continue
		}
		path := filepath.Join(cache, entry.Name())
		lease := cacheLock(filepath.Join(path, ".lease"))
		acquired, err := lease.TryLock()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !acquired {
			continue
		}
		if err := lease.Close(); err != nil {
			return nil, err
		}
		if err := os.RemoveAll(path); err != nil {
			return nil, err
		}
	}
	path, err := os.MkdirTemp(cache, "generation-")
	if err != nil {
		return nil, err
	}
	lease := cacheLock(filepath.Join(path, ".lease"))
	if ok, err := lease.TryLock(); err != nil || !ok {
		_ = lease.Close()
		if err == nil {
			err = fs.ErrExist
		}
		return nil, errors.Join(err, os.RemoveAll(path))
	}
	return &searchDirectory{path: path, cache: cache, lease: lease}, nil
}

func (d *searchDirectory) close() error {
	global := cacheLock(filepath.Join(d.cache, ".lock"))
	if err := global.Lock(); err != nil {
		return errors.Join(err, d.lease.Close())
	}
	defer global.Close()
	if err := d.lease.Close(); err != nil {
		return err
	}
	return os.RemoveAll(d.path)
}

// Called with the search store locked. Reuse one extracted upstream
// executable for all searches in this grant's already leased directory.
func (s *searchStore) openEngine(ctx context.Context) error {
	if s.engine != nil {
		return nil
	}
	var err error
	if s.directory == nil {
		s.directory, err = openSearchDirectory(ctx, s.stateDir)
		if err != nil {
			return err
		}
	}
	s.engine, err = ripgrep.Open(s.directory.path)
	return err
}
