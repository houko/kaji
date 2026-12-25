//go:build !js

package git

import (
	"context"
	"strings"
)

// UnsavedWork lists what a checkout holds that would be lost with its machine: uncommitted changes, commits on no remote and stashes. A worktree answers for itself; the main checkout answers for all branches and for the stashes, which worktrees share.
func (s *Service) UnsavedWork(ctx context.Context, dir, mainCheckout string) ([]string, error) {
	var out []string
	dirty, err := s.WorktreeDirty(ctx, dir, mainCheckout)
	if err != nil {
		return nil, err
	}
	if dirty {
		out = append(out, "uncommitted changes")
	}
	revs := []string{"rev-list", "--count"}
	// A repository without a commit has no HEAD to count from.
	if _, err := runGit(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		revs = append(revs, "HEAD")
	} else if dir != mainCheckout {
		return out, nil
	}
	if dir == mainCheckout {
		revs = append(revs, "--branches")
	}
	count, err := runGit(ctx, dir, append(revs, "--not", "--remotes")...)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(count) != "0" {
		out = append(out, "commits on no remote")
	}
	if dir == mainCheckout {
		if _, err := runGit(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/stash"); err == nil {
			out = append(out, "a stash")
		}
	}
	return out, ctx.Err()
}
