//go:build !js

package git

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// branchFetchTimeout bounds a fetch nobody waits for, so a remote that does not answer holds its callers up no longer than this.
const branchFetchTimeout = 10 * time.Second

// FetchBranch brings refs/remotes/origin/<branch> up to date with origin. It fetches that branch alone, prunes nothing, never moves a local branch, and fails where git would ask for credentials. Calls for the same branch of a repository, from any of its worktrees, share the fetch already running; a caller whose ctx ends stops waiting without ending the fetch for the others.
func (s *Service) FetchBranch(ctx context.Context, repoRoot, branch string) error {
	if err := validateBranchName(ctx, repoRoot, branch); err != nil {
		return err
	}
	return s.fetchRef(ctx, repoRoot, s.repoKey(ctx, repoRoot), "origin", "refs/heads/"+branch, "refs/remotes/origin/"+branch)
}

// upstreamFetchInterval is how long FetchUpstream trusts its last fetch of a branch.
const upstreamFetchInterval = 5 * time.Minute

// FetchUpstream brings the remote-tracking branch that the branch checked out in cwd pulls from up to date, as FetchBranch does, unless that was done less than upstreamFetchInterval ago. The answer says whether the tracking branch moved, or why nothing was fetched: a detached checkout, and a branch without an upstream on a remote, have nothing to fetch.
func (s *Service) FetchUpstream(ctx context.Context, cwd string) (protocol.CheckoutFetchUpstreamResponse, error) {
	var resp protocol.CheckoutFetchUpstreamResponse
	head, err := runGit(ctx, cwd, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		resp.Skipped = protocol.FetchSkippedDetached
		if !s.IsGitRepo(ctx, cwd) {
			resp.Skipped = protocol.FetchSkippedNotGitRepo
		}
		return resp, nil
	}
	out, err := runGit(ctx, cwd, "for-each-ref", "--format=%(upstream:remotename)%00%(upstream:remoteref)%00%(upstream)", strings.TrimSpace(head))
	if err != nil {
		return resp, err
	}
	fields := strings.Split(strings.TrimSpace(out), "\x00")
	if len(fields) != 3 || fields[0] == "" || !strings.HasPrefix(fields[1], "refs/heads/") || !strings.HasPrefix(fields[2], "refs/remotes/") {
		resp.Skipped = protocol.FetchSkippedNoUpstream
		return resp, nil
	}
	remote, from, to := fields[0], fields[1], fields[2]
	repo := s.repoKey(ctx, cwd)
	key := repo + "\x00" + to
	s.fetchedMu.Lock()
	fresh := time.Since(s.fetchedAt[key]) < upstreamFetchInterval
	s.fetchedMu.Unlock()
	if fresh {
		resp.Skipped = protocol.FetchSkippedRecent
		return resp, nil
	}
	before := runGitOut(ctx, cwd, "rev-parse", "--verify", "--quiet", to)
	if err := s.fetchRef(ctx, cwd, repo, remote, from, to); err != nil {
		return resp, err
	}
	s.fetchedMu.Lock()
	if s.fetchedAt == nil {
		s.fetchedAt = make(map[string]time.Time)
	}
	s.fetchedAt[key] = time.Now()
	s.fetchedMu.Unlock()
	resp.Moved = runGitOut(ctx, cwd, "rev-parse", "--verify", "--quiet", to) != before
	return resp, nil
}

// repoKey names the repository of a checkout, the same for all its worktrees.
func (s *Service) repoKey(ctx context.Context, cwd string) string {
	if root, ok := s.MainRepoRoot(ctx, cwd); ok {
		return root
	}
	return cwd
}

// fetchRef brings the remote-tracking branch to up to date with the branch from of remote. repo is the repository's repoKey.
func (s *Service) fetchRef(ctx context.Context, cwd, repo, remote, from, to string) error {
	done := s.fetches.DoChan(repo+"\x00"+to, func() (any, error) {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), branchFetchTimeout)
		defer cancel()
		return nil, s.fetchUnattended(fctx, cwd, remote, "+"+from+":"+to)
	})
	select {
	case res := <-done:
		return res.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) fetchUnattended(ctx context.Context, cwd, remote, refspec string) error {
	args := []string{"fetch", "--quiet", "--no-tags", "--no-prune", "--no-recurse-submodules", "--", remote, refspec}
	return s.withGitHubToken(ctx, cwd, func() string { return resolvedRemote(ctx, cwd, remote) }, func(tokenEnv []string) error {
		return fetchOnce(ctx, cwd, append(unattendedGitEnv(ctx, cwd), tokenEnv...), args)
	})
}

func fetchOnce(ctx context.Context, cwd string, env, args []string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = cwd
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	// ssh and git's HTTP helper outlive a killed git and hold its output open, which Run would otherwise wait for past the timeout.
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return &gitCmdError{args: args, stderr: stderr.String(), err: err}
}

// unattendedGitEnv is gitEnv for a command that talks to a remote with nobody there to answer: git, its askpass programs, Git Credential Manager and ssh fail instead of prompting. Stored credentials, ssh keys and the user's own ssh command still apply.
func unattendedGitEnv(ctx context.Context, cwd string) []string {
	return append(gitEnv("GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GCM_INTERACTIVE=never"), UnattendedSSH(ctx, cwd)...)
}

// UnattendedSSH is the environment that keeps the ssh git runs in cwd from asking anything, with the user's own ssh command otherwise unchanged.
func UnattendedSSH(ctx context.Context, cwd string) []string {
	ssh := os.Getenv("GIT_SSH_COMMAND")
	if ssh == "" {
		ssh = strings.TrimSpace(runGitOut(ctx, cwd, "config", "--get", "core.sshCommand"))
	}
	if ssh == "" {
		// GIT_SSH names a program that git starts without extra options, and GIT_SSH_COMMAND would replace it.
		if os.Getenv("GIT_SSH") != "" {
			return nil
		}
		ssh = "ssh"
	}
	return []string{"GIT_SSH_COMMAND=" + ssh + " -o BatchMode=yes"}
}
