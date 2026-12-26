//go:build !js

package git

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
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

// unmergedCount is what unmergedCommits found for the commits named by key.
type unmergedCount struct {
	key string
	n   int
}

// unmergedCommits counts the commits on the branch of st that neither its base branch nor the default branch has, or 0 when either has their changes, as after a squash or rebase merge. Like LandedIn it reads only what is on disk. It asks git again only after the branch or one of those moved.
func (s *Service) unmergedCommits(ctx context.Context, st protocol.CheckoutStatus) int {
	if st.HeadSHA == "" || st.Branch == "" || strings.HasPrefix(st.Branch, "(") || st.Branch == st.BaseBranch {
		return 0
	}
	fallback := s.DefaultBranch(ctx, st.Cwd)
	if st.Branch == fallback {
		return 0
	}
	// A branch stacked on another one keeps that base after it is merged, so the default branch counts as well.
	var bases []string
	for _, name := range []string{st.BaseBranch, fallback} {
		for _, ref := range []string{"refs/remotes/origin/" + name, "refs/heads/" + name, "refs/remotes/" + name} {
			if commit := s.commitOf(ctx, st.Cwd, ref); commit != "" && !slices.Contains(bases, commit) {
				bases = append(bases, commit)
			}
		}
	}
	if len(bases) == 0 || slices.Contains(bases, st.HeadSHA) {
		return 0
	}
	at := filepath.Clean(st.Cwd)
	key := st.HeadSHA + " " + strings.Join(bases, " ")
	if known, ok := s.unmerged.Load(at); ok && known.(unmergedCount).key == key {
		return known.(unmergedCount).n
	}
	out, err := runGit(ctx, st.Cwd, append([]string{"--no-optional-locks", "rev-list", "--count", st.HeadSHA, "--not"}, bases...)...)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0
	}
	if n > 0 && slices.ContainsFunc(bases, func(base string) bool { return mergesToNothing(ctx, st.Cwd, base, st.HeadSHA) }) {
		n = 0
	}
	// Cut short, the comparison proves nothing.
	if ctx.Err() == nil {
		s.unmerged.Store(at, unmergedCount{key: key, n: n})
	}
	return n
}

// commitOf is the commit the full ref names in the repository of cwd, or "" when it has none.
func (s *Service) commitOf(ctx context.Context, cwd, ref string) string {
	if layout, ok := s.repoLayout(ctx, cwd); ok {
		if exists, ok := readDirectRefExists(layout, ref); ok && !exists {
			return ""
		}
		if commit, ok := readDirectRefOID(layout, ref); ok {
			return commit
		}
	}
	commit, err := revParse(ctx, cwd, ref+"^{commit}")
	if err != nil {
		return ""
	}
	return commit
}

// UnpublishedCommits counts the commits on HEAD that no remote has, those on the local base branch included, unless their work landed in origin's copy of base. A repository without remote branches has 0, as nothing in it is meant to be pushed.
func (s *Service) UnpublishedCommits(ctx context.Context, cwd, base string) (int, error) {
	remotes, err := runGit(ctx, cwd, "for-each-ref", "--count=1", "--format=%(refname)", "refs/remotes")
	if err != nil || strings.TrimSpace(remotes) == "" {
		return 0, err
	}
	out, err := runGit(ctx, cwd, "--no-optional-locks", "rev-list", "--count", "HEAD", "--not", "--remotes")
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil || n == 0 {
		return 0, err
	}
	if base = strings.TrimSpace(base); base == "" {
		base = s.DefaultBranch(ctx, cwd)
	}
	if ref := "refs/remotes/origin/" + base; base != "" && s.resolvesToCommit(ctx, cwd, ref) && mergesToNothing(ctx, cwd, ref, "HEAD") {
		return 0, nil
	}
	return n, nil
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

// CheckoutContains reports whether the current commit of checkout has commit in its history, where commit is one of the repository of cwd. Checkouts of different repositories, clones of each other included, answer false.
func (s *Service) CheckoutContains(ctx context.Context, checkout, cwd, commit string) bool {
	a, okA := s.repoLayout(ctx, checkout)
	b, okB := s.repoLayout(ctx, cwd)
	if !okA || !okB || realPath(a.commonDir) != realPath(b.commonDir) {
		return false
	}
	head, err := revParse(ctx, checkout, "HEAD^{commit}")
	return err == nil && s.IsAncestor(ctx, checkout, commit, head)
}

// BranchContains reports whether branch has commit in its history, going by its local ref and by origin's copy as last fetched.
func (s *Service) BranchContains(ctx context.Context, cwd, branch, commit string) bool {
	for _, ref := range []string{"refs/heads/" + branch, "refs/remotes/origin/" + branch} {
		if s.resolvesToCommit(ctx, cwd, ref) && s.IsAncestor(ctx, cwd, commit, ref) {
			return true
		}
	}
	return false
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
