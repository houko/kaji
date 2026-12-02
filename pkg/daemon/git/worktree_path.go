//go:build !js

package git

import "path/filepath"

// SanitizeBranchSlug turns a branch name into the slug used in default worktree directory names.
func SanitizeBranchSlug(branch string) string { return sanitizeSlug(branch) }

// DefaultWorktreePath is where CreateWorktree places a worktree when no target directory is given.
func DefaultWorktreePath(repoRoot, branch string) string {
	return filepath.Join(filepath.Dir(repoRoot), filepath.Base(repoRoot)+"-wt-"+sanitizeSlug(branch))
}
