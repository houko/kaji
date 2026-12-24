//go:build !js

package git

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

// branchFetchTimeout bounds FetchBranch, so a remote that does not answer holds its callers up no longer than this.
const branchFetchTimeout = 10 * time.Second

// FetchBranch brings refs/remotes/origin/<branch> up to date with origin. It fetches that branch alone, prunes nothing, never moves a local branch, and fails where git would ask for credentials. Calls for the same branch of a repository, from any of its worktrees, share the fetch already running; a caller whose ctx ends stops waiting without ending the fetch for the others.
func (s *Service) FetchBranch(ctx context.Context, repoRoot, branch string) error {
	if err := validateBranchName(ctx, repoRoot, branch); err != nil {
		return err
	}
	key := repoRoot
	if root, ok := s.MainRepoRoot(ctx, repoRoot); ok {
		key = root
	}
	done := s.fetches.DoChan(key+"\x00"+branch, func() (any, error) {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), branchFetchTimeout)
		defer cancel()
		return nil, fetchBranch(fctx, repoRoot, branch)
	})
	select {
	case res := <-done:
		return res.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func fetchBranch(ctx context.Context, repoRoot, branch string) error {
	args := []string{"fetch", "--quiet", "--no-tags", "--no-prune", "--no-recurse-submodules", "origin", "+refs/heads/" + branch + ":refs/remotes/origin/" + branch}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repoRoot
	cmd.Env = unattendedGitEnv(ctx, repoRoot)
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
	env := gitEnv("GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GCM_INTERACTIVE=never")
	ssh := os.Getenv("GIT_SSH_COMMAND")
	if ssh == "" {
		ssh = strings.TrimSpace(runGitOut(ctx, cwd, "config", "--get", "core.sshCommand"))
	}
	if ssh == "" {
		// GIT_SSH names a program that git starts without extra options, and GIT_SSH_COMMAND would replace it.
		if os.Getenv("GIT_SSH") != "" {
			return env
		}
		ssh = "ssh"
	}
	return append(env, "GIT_SSH_COMMAND="+ssh+" -o BatchMode=yes")
}
