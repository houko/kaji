//go:build !js

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/daemon/git"
	"github.com/yldm/kaji/pkg/protocol"
)

// checkpointRefPrefix namespaces the refs that pin turn checkpoints, so git gc keeps them for as long as the agent exists.
const checkpointRefPrefix = "refs/kaji/checkpoints/"

// checkpointRef names the ref pinning one edge ("start" or "end") of an agent turn.
func checkpointRef(agentID, turnID, edge string) string {
	return checkpointRefPrefix + agentID + "/" + turnID + "/" + edge
}

// CaptureGitCheckpoint snapshots the working tree, untracked files that .gitignore does not exclude included, as a commit built in a temporary index, pins it under ref, and returns its SHA. It leaves the index and working tree untouched and returns "" outside a git repository.
func CaptureGitCheckpoint(cwd, ref string) string {
	if strings.TrimSpace(cwd) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sha, err := git.PinSnapshot(ctx, cwd, ref)
	if err != nil {
		return ""
	}
	return sha
}

// deleteGitCheckpoints drops every checkpoint ref an agent pinned in cwd, letting git gc reclaim the snapshots.
func deleteGitCheckpoints(cwd, agentID string) {
	if strings.TrimSpace(cwd) == "" || agentID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := git.DeleteRefs(ctx, cwd, checkpointRefPrefix+agentID+"/"); err != nil {
		log.Printf("agent %s: delete checkpoint refs: %v", agentID, err)
	}
}

// turnDiffStat counts what a turn changed between its start and end checkpoints.
func turnDiffStat(cwd, from, to string) *protocol.TurnDiffStat {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	st, err := git.TurnDiffStat(ctx, cwd, from, to)
	if err != nil {
		return nil
	}
	return &st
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
