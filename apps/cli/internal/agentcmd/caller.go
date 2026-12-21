//go:build !js

package agentcmd

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// runTarget is where `kaji run` places its agent when it is not minting a new workspace.
type runTarget struct {
	callerAgentID string
	workspaceID   string
}

// resolveRunTarget picks the calling agent (subagent in its workspace) or, failing that, $KAJI_WORKSPACE_ID when it names an existing workspace.
func resolveRunTarget(ctx context.Context, cl *client.Client) (runTarget, bool) {
	if caller := cmdutil.ResolveCallerAgentID(ctx, cl); caller != "" {
		return runTarget{callerAgentID: caller}, true
	}
	wsID := strings.TrimSpace(os.Getenv("KAJI_WORKSPACE_ID"))
	if wsID == "" || !cmdutil.AmbientTargetsDaemon() {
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
		cmdutil.PrintOutput(res, func() {
			fmt.Printf("\n[%s] finished (%s)\n", res.Agent.ID, res.Agent.Status)
		})
		return nil
	}
	cmdutil.PrintOutput(ag, func() {
		if ag.ParentAgentID != "" {
			fmt.Printf("Started subagent %s of %s in workspace %s (%s)\n", ag.ID, ag.ParentAgentID, ag.WorkspaceID, ag.Cwd)
			return
		}
		fmt.Printf("Started agent %s in workspace %s (%s)\n", ag.ID, ag.WorkspaceID, ag.Cwd)
	})
	return nil
}
