//go:build !js

package git

import (
	"context"
	"fmt"
	"strings"
)

// LandedIn reports whether everything rev changed since it left base is in base already, as after a squash or rebase merge, which leaves rev's own commits out of base's history. base is a branch name, empty for the default branch, and counts with its local ref and with origin's copy. It reads only what is on disk, so a merge on the forge shows once base was fetched.
//
// The proof is that merging rev into base would change nothing. A conflict, a git without `merge-tree --write-tree` (before 2.38) and a rev with no changes of its own all answer false, so false means "not proven" and never "not landed".
func (s *Service) LandedIn(ctx context.Context, cwd, rev, base string) bool {
	if base = strings.TrimSpace(base); base == "" {
		base = s.DefaultBranch(ctx, cwd)
	}
	if rev == "" || base == "" || strings.HasPrefix(rev, "-") || strings.HasPrefix(base, "-") {
		return false
	}
	for _, ref := range []string{"refs/remotes/origin/" + base, "refs/heads/" + base} {
		if s.resolvesToCommit(ctx, cwd, ref) && mergesToNothing(ctx, cwd, ref, rev) {
			return true
		}
	}
	return false
}

// mergesToNothing reports whether merging rev into base leaves base's tree as it is although rev changed something since they parted. Commits whose changes cancel out would merge to nothing as well, but nothing of them ever reached base.
func mergesToNothing(ctx context.Context, cwd, base, rev string) bool {
	point, err := runGit(ctx, cwd, "merge-base", base, rev)
	if err != nil {
		return false
	}
	trees, err := runGit(ctx, cwd, "rev-parse", base+"^{tree}", strings.TrimSpace(point)+"^{tree}", rev+"^{tree}")
	fields := strings.Fields(trees)
	if err != nil || len(fields) != 3 || fields[1] == fields[2] {
		return false
	}
	merged, err := runGit(ctx, cwd, "merge-tree", "--write-tree", "--no-messages", base, rev)
	return err == nil && strings.TrimSpace(merged) == fields[0]
}

// DeleteLandedBranch deletes a local branch whose work is in base: with `git branch -d`, and when git refuses because the commits themselves are not merged, by force once LandedIn proves that their changes are. Otherwise the branch stays and the error carries git's reason.
func (s *Service) DeleteLandedBranch(ctx context.Context, repoRoot, branch, base string) error {
	refused := s.DeleteMergedBranch(ctx, repoRoot, branch)
	if refused == nil {
		return nil
	}
	commit := s.BranchCommit(ctx, repoRoot, branch)
	if commit == "" || !s.LandedIn(ctx, repoRoot, commit, base) {
		return refused
	}
	// A commit made since is not part of what was proven.
	if now := s.BranchCommit(ctx, repoRoot, branch); now != commit {
		return fmt.Errorf("%w (the branch moved while it was checked)", refused)
	}
	return s.ForceDeleteBranch(ctx, repoRoot, branch)
}
