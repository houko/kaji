//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// scheduleWorkspaceOps creates and archives the per-run workspaces of isolated schedules (Paseo's schedule run workspaces).
type scheduleWorkspaceOps struct{ d *Daemon }

func (o scheduleWorkspaceOps) CreateRunWorkspace(ctx context.Context, sc protocol.Schedule) (protocol.Workspace, error) {
	if sc.Cwd == "" {
		return protocol.Workspace{}, errors.New("isolated schedules require a working directory")
	}
	worktree := sc.Isolation == protocol.ScheduleIsolationWorktree
	if worktree && !o.d.git.IsGitRepo(ctx, sc.Cwd) {
		return protocol.Workspace{}, fmt.Errorf("worktree isolation requires a git repository: %s", sc.Cwd)
	}
	title := sc.Name
	if title == "" {
		title = sc.ID
	}
	resp, err := o.d.createWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            sc.Cwd,
		Title:          fmt.Sprintf("%s %s", title, time.Now().Format("2006-01-02 15:04")),
		CreateWorktree: worktree,
	})
	if err != nil {
		return protocol.Workspace{}, err
	}
	return resp.Workspace, nil
}

// ArchiveWorkspace hides a finished run workspace; worktrees stay on disk so the run's commits are not lost.
func (o scheduleWorkspaceOps) ArchiveWorkspace(_ context.Context, workspaceID string) error {
	ws, ok, err := o.d.store.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("workspace %q not found", workspaceID)
	}
	now := time.Now().UTC()
	ws.Archived = true
	ws.ArchivedAt = &now
	ws.SnoozedUntil = nil
	saved, err := o.d.store.SaveWorkspace(ws)
	if err != nil {
		return err
	}
	o.d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	return nil
}

// ProcessEnv is the workspace environment a schedule's pre-run gate runs with, the same one terminals and scripts get.
func (o scheduleWorkspaceOps) ProcessEnv(workspaceID, cwd string) map[string]string {
	return o.d.workspaceProcessEnv(workspaceID, cwd)
}

// RedactOutput masks the workspace's secrets in a pre-run gate's output.
func (o scheduleWorkspaceOps) RedactOutput(workspaceID, text string) string {
	return o.d.secretRedactor(workspaceID).Redact(text)
}
