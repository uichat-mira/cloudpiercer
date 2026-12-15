//go:build linux || darwin || windows

package dcgrant

import (
	"context"

	"github.com/uichat-mira/cloudpiercer/internal/localfs"
)

// SearchFileNames performs only local filename selection, without a session.
func (g *Grant) SearchFileNames(ctx context.Context, dir string, query localfs.FileQuery) ([]string, error) {
	if err := g.authorize(ctx, "start_search", dir); err != nil {
		return nil, err
	}
	names, err := g.Files.SearchFileNames(ctx, dir, query)
	return names, localError(err)
}

// SearchText performs a bounded local scan without creating a search session.
func (g *Grant) SearchText(ctx context.Context, dir string, q localfs.TextQuery) (localfs.TextResults, error) {
	if err := g.authorize(ctx, "start_search", dir); err != nil {
		return localfs.TextResults{}, err
	}
	s, err := g.lockSearches(ctx, "start_search")
	if err != nil {
		return localfs.TextResults{}, err
	}
	err = s.openEngine(ctx)
	engine := s.engine
	s.mu.Unlock()
	if err != nil {
		return localfs.TextResults{}, localError(err)
	}
	result, err := g.Files.SearchText(ctx, engine, dir, q)
	return result, localError(err)
}
