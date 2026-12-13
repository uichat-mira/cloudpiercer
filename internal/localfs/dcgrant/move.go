//go:build linux || darwin || windows

// DC v0.3.5 handleMoveFile and src/utils/rename.ts, ordinary local rename.
// MIT © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.
package dcgrant

import "context"

// MoveFile checks the source and destination under the same tool grant.
func (g *Grant) MoveFile(ctx context.Context, source, destination string) (string, error) {
	if err := g.authorize(ctx, "move_file", source); err != nil {
		return "", err
	}
	if err := g.authorize(ctx, "move_file", destination); err != nil {
		return "", err
	}
	if err := g.Files.MoveRegular(ctx, source, destination); err != nil {
		return "", localError(err)
	}
	return "Successfully moved " + source + " to " + destination, nil
}
