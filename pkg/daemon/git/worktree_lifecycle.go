//go:build !js

package git

import "context"

// PruneWorktrees drops registrations of worktrees whose directories were deleted, so the same path can be added again.
func (s *Service) PruneWorktrees(ctx context.Context, repoRoot string) error {
	_, err := runGit(ctx, repoRoot, "worktree", "prune")
	return err
}
