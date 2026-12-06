//go:build !js

package git

import (
	"context"
	"path/filepath"
	"strings"
)

// MainRepoRoot returns the main checkout of the repository containing cwd: for a linked worktree it is the checkout that owns the shared .git directory, otherwise the work tree's top level. It returns false when cwd is not inside a git work tree.
func (s *Service) MainRepoRoot(ctx context.Context, cwd string) (string, bool) {
	out, err := runGit(ctx, cwd, "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel")
	if err != nil {
		return "", false
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return "", false
	}
	commonDir := filepath.Clean(strings.TrimSpace(lines[0]))
	topLevel := filepath.Clean(strings.TrimSpace(lines[1]))
	// A non-bare repository keeps its common dir at <main checkout>/.git; anything else (bare repos, custom GIT_DIR) falls back to the work tree's own root.
	if filepath.Base(commonDir) == ".git" {
		return filepath.Dir(commonDir), true
	}
	return topLevel, true
}
