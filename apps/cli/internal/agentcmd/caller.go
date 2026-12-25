//go:build !js

package agentcmd

import (
	"context"
	"errors"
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

// dir is the directory the daemon gives an agent created for the target without one of its own.
func (t runTarget) dir(ctx context.Context, cl *client.Client) (string, error) {
	if t.callerAgentID != "" {
		a, err := cl.GetAgent(ctx, t.callerAgentID)
		return a.Cwd, err
	}
	ws, err := cmdutil.FindWorkspace(ctx, cl, t.workspaceID)
	return ws.Cwd, err
}

// checkRunConfig refuses a run the daemon would refuse, or start with a model, mode, thinking option or provider option its provider does not have, and returns the provider options of the --option flags. Only what the flags name is checked against the catalog, as it is in the directory dir.
func checkRunConfig(ctx context.Context, cl *client.Client, cfg protocol.AgentConfig, dir, callerAgentID string, modeGiven bool, options []string) (map[string]any, error) {
	provider, model := cfg.Provider, cfg.Model
	if cfg.ProfileID != "" {
		p, err := cmdutil.FindProfile(ctx, cl, cfg.ProfileID)
		if err != nil {
			return nil, err
		}
		provider = cmdutil.FirstNonEmpty(provider, p.Provider)
		if provider == p.Provider {
			model = cmdutil.FirstNonEmpty(model, p.Model)
		}
	}
	if provider == "" {
		if callerAgentID == "" {
			return nil, errors.New("no provider given: pass --provider or a --profile that names one")
		}
		if cfg.Model == "" && cfg.ThinkingOption == "" && !modeGiven && len(options) == 0 {
			return nil, nil
		}
		var err error
		if provider, model, err = inheritedModel(ctx, cl, callerAgentID, model); err != nil {
			return nil, err
		}
	}
	p, err := cmdutil.FindProvider(ctx, cl, provider)
	if err != nil {
		return nil, err
	}
	if err := cmdutil.CheckProviderReady(p); err != nil {
		return nil, err
	}
	choice := cmdutil.ProviderChoice{Model: cfg.Model, Thinking: cfg.ThinkingOption, Options: options, CurrentModel: model, Dir: dir}
	if modeGiven {
		choice.Mode = cfg.Mode
	}
	return cmdutil.CheckProviderChoice(ctx, cl, p, choice)
}

// inheritedModel is the provider and model the daemon gives a subagent whose run names no provider: the caller's, or the model chosen for subagents while its provider is ready and the run names no model either.
func inheritedModel(ctx context.Context, cl *client.Client, callerAgentID, model string) (string, string, error) {
	caller, err := cl.GetAgent(ctx, callerAgentID)
	if err != nil {
		return "", "", err
	}
	if model != "" {
		return caller.Provider, model, nil
	}
	conf, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		return "", "", err
	}
	if chosen := conf.ChildAgentModel; chosen.Provider != "" {
		if p, err := cmdutil.FindProvider(ctx, cl, chosen.Provider); err == nil && p.Enabled && p.Status == protocol.ProviderStatusReady {
			return chosen.Provider, chosen.Model, nil
		}
	}
	return caller.Provider, caller.Model, nil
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
