//go:build !js

package git

import (
	"context"
)

// MainRepoRoot returns the main checkout of the repository containing cwd: for a linked worktree it is the checkout that owns the shared .git directory, otherwise the work tree's top level. It returns false when cwd is not inside a git work tree.
func (s *Service) MainRepoRoot(ctx context.Context, cwd string) (string, bool) {
	if layout, ok := s.repoLayout(ctx, cwd); ok {
		return layout.mainRoot, true
	}
	return "", false
}
