//go:build !js

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// CaptureGitCheckpoint creates a non-destructive git snapshot SHA representing the current
// working tree (using `git stash create` when dirty, or `HEAD` when clean). Returns "" if not a git repo.
func CaptureGitCheckpoint(cwd string) string {
	if strings.TrimSpace(cwd) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Ensure cwd is inside a git repository.
	check := exec.CommandContext(ctx, "git", "rev-parse", "--is-inside-work-tree")
	check.Dir = cwd
	if out, err := check.Output(); err != nil || strings.TrimSpace(string(out)) != "true" {
		return ""
	}

	// `git stash create` builds a dangling commit of tracked staged+unstaged state without touching the worktree.
	stashCmd := exec.CommandContext(ctx, "git", "stash", "create")
	stashCmd.Dir = cwd
	if out, err := stashCmd.Output(); err == nil {
		if sha := strings.TrimSpace(string(out)); sha != "" {
			return sha
		}
	}

	// Working tree is clean -> record HEAD commit SHA.
	headCmd := exec.CommandContext(ctx, "git", "rev-parse", "HEAD")
	headCmd.Dir = cwd
	if out, err := headCmd.Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	return ""
}

// RestoreGitCheckpoint restores tracked workspace files to the exact tree recorded in ref.
func RestoreGitCheckpoint(cwd, ref string) error {
	if strings.TrimSpace(cwd) == "" || strings.TrimSpace(ref) == "" {
		return errors.New("checkpoint ref unavailable for this turn")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "checkout", ref, "--", ".")
	cmd.Dir = cwd
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("restore checkpoint %s: %s", ref[:min(8, len(ref))], msg)
	}
	return nil
}
