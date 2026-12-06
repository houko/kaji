//go:build !js

package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/protocol"
)

// ambientTargetsDaemon reports whether KAJI_AGENT_ID / KAJI_WORKSPACE_ID describe the daemon this command talks to. They belong to the daemon that launched the process, so a command aimed elsewhere with --host or --home has no caller there.
func ambientTargetsDaemon() bool {
	return flagHost == "" && flagHome == ""
}

// resolveCallerAgentID returns the agent running this command ($KAJI_AGENT_ID) after confirming the daemon knows it, or "".
func resolveCallerAgentID(ctx context.Context, cl *client.Client) string {
	id := strings.TrimSpace(os.Getenv("KAJI_AGENT_ID"))
	if id == "" || !ambientTargetsDaemon() {
		return ""
	}
	ag, err := cl.GetAgent(ctx, id)
	if err != nil || ag.ID != id {
		return ""
	}
	return id
}

// runTarget is where `kaji run` places its agent when it is not minting a new workspace.
type runTarget struct {
	callerAgentID string
	workspaceID   string
}

// resolveRunTarget picks the calling agent (subagent in its workspace) or, failing that, $KAJI_WORKSPACE_ID when it names an existing workspace.
func resolveRunTarget(ctx context.Context, cl *client.Client) (runTarget, bool) {
	if caller := resolveCallerAgentID(ctx, cl); caller != "" {
		return runTarget{callerAgentID: caller}, true
	}
	wsID := strings.TrimSpace(os.Getenv("KAJI_WORKSPACE_ID"))
	if wsID == "" || !ambientTargetsDaemon() {
		return runTarget{}, false
	}
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil {
		return runTarget{}, false
	}
	for _, ws := range list {
		if ws.ID == wsID {
			return runTarget{workspaceID: wsID}, true
		}
	}
	return runTarget{}, false
}

// finishRun prints the created agent, or waits for its turn when --wait is set.
func finishRun(ctx context.Context, cl *client.Client, ag protocol.AgentSnapshot, wait bool) error {
	if wait {
		res, err := cl.WaitForFinish(ctx, ag.ID, 300000)
		if err != nil {
			return err
		}
		printOutput(res, func() {
			fmt.Printf("\n[%s] finished (%s)\n", res.Agent.ID, res.Agent.Status)
		})
		return nil
	}
	printOutput(ag, func() {
		if ag.ParentAgentID != "" {
			fmt.Printf("Started subagent %s of %s in workspace %s (%s)\n", ag.ID, ag.ParentAgentID, ag.WorkspaceID, ag.Cwd)
			return
		}
		fmt.Printf("Started agent %s in workspace %s (%s)\n", ag.ID, ag.WorkspaceID, ag.Cwd)
	})
	return nil
}
