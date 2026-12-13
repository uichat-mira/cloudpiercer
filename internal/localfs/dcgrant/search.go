//go:build linux || darwin || windows

package dcgrant

import "context"

// SearchFileNames performs only local filename selection, without a session.
func (g *Grant) SearchFileNames(ctx context.Context, dir, pattern string) ([]string, error) {
	if err := g.authorize(ctx, "start_search", dir); err != nil {
		return nil, err
	}
	names, err := g.Files.SearchFileNames(ctx, dir, pattern)
	return names, localError(err)
}
