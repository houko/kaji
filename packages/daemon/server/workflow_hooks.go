//go:build !js

package server

import (
	"context"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/daemon/workflows"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workflow hook events Kaji dispatches to workflows declaring `trigger: hook:<event>`. Provider hook events forwarded by `kaji hooks <provider> <event>` are dispatched under their own names.
const (
	hookWorktreeCreated = "worktree.created"
	hookAgentFinished   = "agent.finished"
	hookAgentError      = "agent.error"
)

// wireWorkflowHooks lets workflow agent states create worktrees through the daemon's git service, resumes interrupted state-machine runs, and dispatches agent lifecycle transitions to hook-triggered workflows.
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
	last := map[string]protocol.AgentStatus{}
	d.unsubHook = d.agents.Subscribe("daemon-workflow-hooks", agent.Listener{
		OnAgentUpdate: func(snap protocol.AgentSnapshot) {
			mu.Lock()
			prev, seen := last[snap.ID]
			last[snap.ID] = snap.Status
			mu.Unlock()
			if !seen || prev == snap.Status {
				return
			}
			// Agents a workflow started report through the workflow itself; dispatching them again would let a hook workflow trigger itself.
			if snap.Labels[workflows.LabelWorkflowRun] != "" || snap.Labels[workflows.LabelWorkflowState] != "" {
				return
			}
			event := ""
			switch {
			case snap.Status == protocol.AgentStatusError:
				event = hookAgentError
			case snap.Status == protocol.AgentStatusIdle && prev == protocol.AgentStatusRunning:
				event = hookAgentFinished
			default:
				return
			}
			go d.dispatchWorkflowHook(event, snap.Cwd, map[string]string{
				"agentId":  snap.ID,
				"provider": snap.Provider,
				"title":    snap.Title,
				"cwd":      snap.Cwd,
				"status":   string(snap.Status),
				"error":    snap.LastError,
			})
		},
		OnDeleted: func(agentID string) {
			mu.Lock()
			delete(last, agentID)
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
