//go:build !js

package server

import (
	"context"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/workflows"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workflow hook events Kaji dispatches to workflows declaring `trigger: hook:<event>`. Provider hook events forwarded by `kaji hooks <provider> <event>` are dispatched under their own names.
const (
	hookWorktreeCreated = "worktree.created"
	hookSessionFinished = "session.finished"
	hookSessionError    = "session.error"
)

// wireWorkflowHooks lets workflow session states create worktrees through the daemon's git service, resumes interrupted state-machine runs, and dispatches session lifecycle transitions to hook-triggered workflows.
func (d *Daemon) wireWorkflowHooks() {
	d.workflows.SetWorktreeCreator(func(ctx context.Context, repoRoot, branch, base string) (string, error) {
		wtDir, err := d.git.CreateWorktree(ctx, repoRoot, branch, base, "")
		if err != nil {
			return "", err
		}
		if d.plugins.IsEnabled("worktree-include") {
			_, _ = d.git.ApplyWorktreeInclude(ctx, repoRoot, wtDir)
		}
		d.shareWorktreeDirectories(ctx, repoRoot, wtDir)
		_ = d.plugins.RunHook(ctx, "onWorktreeCreate", wtDir, map[string]any{
			"repoRoot":    repoRoot,
			"worktreeDir": wtDir,
			"branch":      branch,
			"baseBranch":  base,
		})
		return wtDir, nil
	})
	// Resume interrupted runs only now that worktree targets can be served.
	d.workflows.RecoverMachineRuns()
	d.workflows.RecoverStepRuns()

	var mu sync.Mutex
	last := map[string]protocol.SessionStatus{}
	d.unsubHook = d.sessions.Subscribe("daemon-workflow-hooks", session.Listener{
		OnSessionUpdate: func(snap protocol.SessionSnapshot) {
			mu.Lock()
			prev, seen := last[snap.ID]
			last[snap.ID] = snap.Status
			mu.Unlock()
			if !seen || prev == snap.Status {
				return
			}
			// Sessions a workflow started report through the workflow itself; dispatching them again would let a hook workflow trigger itself.
			if snap.Labels[workflows.LabelWorkflowRun] != "" || snap.Labels[workflows.LabelWorkflowState] != "" {
				return
			}
			event := ""
			switch {
			case snap.Status == protocol.SessionStatusError:
				event = hookSessionError
			case snap.Status == protocol.SessionStatusIdle && prev == protocol.SessionStatusRunning:
				event = hookSessionFinished
			default:
				return
			}
			go d.dispatchWorkflowHook(event, snap.Cwd, map[string]string{
				"sessionId": snap.ID,
				"provider":  snap.Provider,
				"title":     snap.Title,
				"cwd":       snap.Cwd,
				"status":    string(snap.Status),
				"error":     snap.LastError,
			})
		},
		OnDeleted: func(sessionID string) {
			mu.Lock()
			delete(last, sessionID)
			mu.Unlock()
		},
	})
}

// dispatchWorkflowHook starts the workflows triggered by event.
func (d *Daemon) dispatchWorkflowHook(event, cwd string, payload map[string]string) {
	if d.workflows == nil || event == "" {
		return
	}
	d.workflows.DispatchHook(event, cwd, payload)
}
