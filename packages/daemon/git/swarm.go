//go:build !js

package git

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SwarmBase is the state of a checkout that swarm workers branch off.
type SwarmBase struct {
	HeadSHA   string
	RemoteURL string
	// Pushed means origin has the HEAD commit, so another host can fetch it.
	Pushed bool
	// Dirty means the checkout has changes that are not committed, which a new worktree does not get.
	Dirty bool
}

// SwarmBase reads what workers started from the checkout at cwd build on.
func (s *Service) SwarmBase(ctx context.Context, cwd string) (SwarmBase, error) {
	head, err := revParse(ctx, cwd, "HEAD")
	if err != nil {
		return SwarmBase{}, errors.New("a swarm needs a git repository with at least one commit, since every worker gets its own worktree")
	}
	b := SwarmBase{HeadSHA: head, RemoteURL: s.RemoteURL(ctx, cwd)}
	if b.RemoteURL != "" {
		out, err := runGit(ctx, cwd, "rev-list", "--count", "--max-count=1", head, "--not", "--remotes=origin")
		b.Pushed = err == nil && strings.TrimSpace(out) == "0"
	}
	if out, err := runGit(ctx, cwd, "status", "--porcelain"); err == nil {
		b.Dirty = strings.TrimSpace(out) != ""
	}
	return b, nil
}

// TakeSwarmBranch brings a remote worker's branch, whose commits origin lacks are in bundle ("" for none), into the repository at repoDir and returns the name it has there.
func (s *Service) TakeSwarmBranch(ctx context.Context, repoDir string, g protocol.SessionMoveGit, bundle, branch string) (string, error) {
	g.Branch = branch
	return s.PrepareMoveBranch(ctx, repoDir, g, bundle, branch)
}

var objectIDPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// fetchMissingCommit fetches origin when base is a commit ID this repository does not have yet, as when another host names the commit to start from.
func (s *Service) fetchMissingCommit(ctx context.Context, repoRoot, base string) {
	if !objectIDPattern.MatchString(base) || s.hasCommit(ctx, repoRoot, base) {
		return
	}
	if _, err := runGit(ctx, repoRoot, "fetch", "--quiet", "--no-tags", "origin"); err != nil {
		s.Log.Info("fetching origin for the start commit of a worktree failed", "repo", repoRoot, "commit", base, "err", err)
	}
}
