//go:build !js

package session

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// checkpointRefPrefix namespaces the refs that pin turn checkpoints, so git gc keeps them for as long as the session exists.
const checkpointRefPrefix = "refs/kaji/checkpoints/"

// checkpointRef names the ref pinning one edge ("start" or "end") of a session turn.
func checkpointRef(sessionID, turnID, edge string) string {
	return checkpointRefPrefix + sessionID + "/" + turnID + "/" + edge
}

// CaptureGitCheckpoint snapshots the working tree, untracked files that .gitignore does not exclude included, as a commit built in a temporary index, pins it under ref, and returns its SHA. It leaves the index and working tree untouched and returns "" outside a git repository or when ctx ends first.
func CaptureGitCheckpoint(ctx context.Context, cwd, ref string) string {
	if strings.TrimSpace(cwd) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	sha, err := git.PinCheckpoint(ctx, cwd, ref)
	if err != nil {
		return ""
	}
	return sha
}

// deleteGitCheckpoints drops every checkpoint ref a session pinned in cwd, letting git gc reclaim the snapshots.
func deleteGitCheckpoints(cwd, sessionID string) {
	if strings.TrimSpace(cwd) == "" || sessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := git.DeleteRefs(ctx, cwd, checkpointRefPrefix+sessionID+"/"); err != nil {
		log.Printf("session %s: delete checkpoint refs: %v", sessionID, err)
	}
}

// turnDiffStat counts what a turn changed between its start and end checkpoints.
func turnDiffStat(ctx context.Context, cwd, from, to string) *protocol.TurnDiffStat {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	st, err := git.TurnDiffStat(ctx, cwd, from, to)
	if err != nil {
		return nil
	}
	return &st
}

// turnDiffNames lists the files a turn changed between its start and end checkpoints, relative to the repository root, giving up when ctx ends.
func turnDiffNames(ctx context.Context, cwd, from, to string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return git.TurnDiffNames(ctx, cwd, from, to)
}

// pinForkedCheckpoints pins a fork's copy of its parent's turn checkpoints under the fork's own refs, so deleting the parent does not let git gc drop the snapshots the fork's turn diffs and rewinds still read.
func pinForkedCheckpoints(cwd, sessionID string, rows []protocol.TimelineRow) {
	if strings.TrimSpace(cwd) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, r := range rows {
		if r.Item.TurnID == "" {
			continue
		}
		if r.Item.CheckpointRef != "" {
			if err := git.PinRef(ctx, cwd, checkpointRef(sessionID, r.Item.TurnID, "start"), r.Item.CheckpointRef); err != nil {
				log.Printf("session %s: pin forked checkpoint: %v", sessionID, err)
			}
		}
		if r.Item.EndCheckpointRef != "" {
			if err := git.PinRef(ctx, cwd, checkpointRef(sessionID, r.Item.TurnID, "end"), r.Item.EndCheckpointRef); err != nil {
				log.Printf("session %s: pin forked checkpoint: %v", sessionID, err)
			}
		}
	}
}

// pinForkedCheckpointRefs pins pre-extracted turn checkpoints under the fork's own refs without loading full timeline rows.
func pinForkedCheckpointRefs(cwd, sessionID string, checkpoints []store.TimelineCheckpoint) {
	if strings.TrimSpace(cwd) == "" || len(checkpoints) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, cp := range checkpoints {
		if cp.TurnID == "" {
			continue
		}
		if cp.CheckpointRef != "" {
			if err := git.PinRef(ctx, cwd, checkpointRef(sessionID, cp.TurnID, "start"), cp.CheckpointRef); err != nil {
				log.Printf("session %s: pin forked checkpoint: %v", sessionID, err)
			}
		}
		if cp.EndCheckpointRef != "" {
			if err := git.PinRef(ctx, cwd, checkpointRef(sessionID, cp.TurnID, "end"), cp.EndCheckpointRef); err != nil {
				log.Printf("session %s: pin forked checkpoint: %v", sessionID, err)
			}
		}
	}
}

// RestoreGitCheckpoint restores the workspace files recorded in ref, untracked ones included, without touching the index or removing files the checkpoint does not hold.
func RestoreGitCheckpoint(cwd, ref string) error {
	if strings.TrimSpace(cwd) == "" || strings.TrimSpace(ref) == "" {
		return errors.New("checkpoint ref unavailable for this turn")
	}
	if err := git.RestoreSnapshot(context.Background(), cwd, ref); err != nil {
		return fmt.Errorf("restore checkpoint %s: %w", ref[:min(8, len(ref))], err)
	}
	return nil
}
