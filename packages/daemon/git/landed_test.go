//go:build !js

package git

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// landedRepo is a repository with a feature branch of two commits, both on the same file, and main checked out.
func landedRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	mustGit(t, repo, "init", "--quiet", "-b", "main")
	mustGit(t, repo, "config", "user.name", "t")
	mustGit(t, repo, "config", "user.email", "t@example.com")
	commitFile(t, repo, "app.txt", "one\n", "base")
	mustGit(t, repo, "checkout", "--quiet", "-b", "feat")
	commitFile(t, repo, "feature.txt", "half\n", "feat: half")
	commitFile(t, repo, "feature.txt", "half\nwhole\n", "feat: whole")
	mustGit(t, repo, "checkout", "--quiet", "main")
	return repo
}

func commitFile(t *testing.T, repo, name, body, message string) {
	t.Helper()
	writeFile(t, filepath.Join(repo, name), body)
	mustGit(t, repo, "add", name)
	mustGit(t, repo, "commit", "--quiet", "-m", message)
}

func squashFeat(t *testing.T, repo string) {
	t.Helper()
	mustGit(t, repo, "merge", "--quiet", "--squash", "feat")
	mustGit(t, repo, "commit", "--quiet", "-m", "feat (#1)")
}

func TestLandedIn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, repo string)
		want  bool
	}{
		{name: "never merged", setup: func(*testing.T, string) {}},
		{name: "squash merged", setup: squashFeat, want: true},
		{name: "squash merged and the base went on elsewhere", want: true, setup: func(t *testing.T, repo string) {
			squashFeat(t, repo)
			commitFile(t, repo, "app.txt", "two\n", "later work")
		}},
		{name: "rebase merged", want: true, setup: func(t *testing.T, repo string) {
			commitFile(t, repo, "app.txt", "two\n", "meanwhile")
			mustGit(t, repo, "cherry-pick", "main..feat")
		}},
		{name: "a commit after the squash merge", setup: func(t *testing.T, repo string) {
			squashFeat(t, repo)
			mustGit(t, repo, "checkout", "--quiet", "feat")
			commitFile(t, repo, "feature.txt", "half\nwhole\nmore\n", "feat: more")
			mustGit(t, repo, "checkout", "--quiet", "main")
		}},
		{name: "only the first commit was taken", setup: func(t *testing.T, repo string) {
			mustGit(t, repo, "cherry-pick", "feat~1")
		}},
		{name: "taken and reverted", setup: func(t *testing.T, repo string) {
			squashFeat(t, repo)
			mustGit(t, repo, "revert", "--no-edit", "HEAD")
		}},
		{name: "commits that cancel out", setup: func(t *testing.T, repo string) {
			mustGit(t, repo, "checkout", "--quiet", "feat")
			mustGit(t, repo, "rm", "--quiet", "feature.txt")
			mustGit(t, repo, "commit", "--quiet", "-m", "drop it")
			mustGit(t, repo, "checkout", "--quiet", "main")
		}},
		{name: "landed on origin only", want: true, setup: func(t *testing.T, repo string) {
			before := strings.TrimSpace(mustGit(t, repo, "rev-parse", "main"))
			squashFeat(t, repo)
			mustGit(t, repo, "update-ref", "refs/remotes/origin/main", "main")
			mustGit(t, repo, "reset", "--quiet", "--hard", before)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := landedRepo(t)
			tc.setup(t, repo)
			if got := NewService().LandedIn(context.Background(), repo, "feat", "main"); got != tc.want {
				t.Fatalf("LandedIn = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDeleteLandedBranch(t *testing.T) {
	ctx, s, repo := context.Background(), NewService(), landedRepo(t)
	if err := s.DeleteLandedBranch(ctx, repo, "feat", "main"); err == nil || s.BranchCommit(ctx, repo, "feat") == "" {
		t.Fatalf("deleting unmerged work: %v", err)
	}
	squashFeat(t, repo)
	// The default branch stands in for a base nobody recorded.
	if err := s.DeleteLandedBranch(ctx, repo, "feat", ""); err != nil || s.BranchCommit(ctx, repo, "feat") != "" {
		t.Fatalf("deleting squash-merged work: %v", err)
	}
}

func TestCheckoutAndBranchContain(t *testing.T) {
	ctx := context.Background()
	s := NewService()
	repo := landedRepo(t)
	feat := s.BranchCommit(ctx, repo, "feat")
	lead := filepath.Join(t.TempDir(), "lead")
	mustGit(t, repo, "worktree", "add", "--quiet", "-b", "lead", lead, "main")
	if s.CheckoutContains(ctx, lead, repo, feat) || s.BranchContains(ctx, repo, "lead", feat) {
		t.Fatal("contained before the merge")
	}
	mustGit(t, lead, "merge", "--quiet", "--no-ff", "-m", "merge", "feat")
	if !s.CheckoutContains(ctx, lead, repo, feat) || !s.BranchContains(ctx, repo, "lead", feat) {
		t.Fatal("not contained after the merge")
	}
	if s.BranchContains(ctx, repo, "main", feat) || s.BranchContains(ctx, repo, feat, feat) || s.BranchContains(ctx, repo, "", feat) {
		t.Fatal("contained in a branch without the commit or in no branch")
	}
	// A clone has the same commits but would not keep them for this repository.
	clone := filepath.Join(t.TempDir(), "clone")
	mustGit(t, repo, "clone", "--quiet", "--branch", "lead", repo, clone)
	if s.CheckoutContains(ctx, clone, repo, feat) || s.CheckoutContains(ctx, t.TempDir(), repo, feat) {
		t.Fatal("another repository counts as the lead's checkout")
	}
	if !s.BranchContains(ctx, clone, "feat", feat) {
		t.Fatal("origin's copy of the branch does not count")
	}
}
