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
	result, err := g.Files.SearchText(ctx, dir, q)
	return result, localError(err)
}
