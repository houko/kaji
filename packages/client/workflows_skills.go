package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Bundled orchestration skills ---

func (c *Client) AgentSkillsStatus(ctx context.Context) (protocol.AgentSkillsSnapshot, error) {
	var out protocol.AgentSkillsSnapshot
	err := c.Call(ctx, protocol.MsgAgentSkillsStatusReq, nil, &out)
	return out, err
}

// SaveAgentSkillSelection replaces the selection. When the result's ConfirmationRequired is set nothing changed; retry with those names in confirmedRemovals.
func (c *Client) SaveAgentSkillSelection(ctx context.Context, sel protocol.AgentSkillSelection, confirmedRemovals []string) (protocol.AgentSkillsSnapshot, error) {
	var out protocol.AgentSkillsSnapshot
	err := c.Call(ctx, protocol.MsgAgentSkillsSaveReq, protocol.AgentSkillsSaveRequest{Selection: sel, ConfirmedRemovals: confirmedRemovals}, &out)
	return out, err
}

func (c *Client) ReconcileAgentSkills(ctx context.Context) (protocol.AgentSkillsSnapshot, error) {
	var out protocol.AgentSkillsSnapshot
	err := c.Call(ctx, protocol.MsgAgentSkillsReconcileReq, nil, &out)
	return out, err
}

func (c *Client) UninstallAgentSkills(ctx context.Context) (protocol.AgentSkillsSnapshot, error) {
	var out protocol.AgentSkillsSnapshot
	err := c.Call(ctx, protocol.MsgAgentSkillsUninstallReq, nil, &out)
	return out, err
}

// --- Workflow gates ---

// ResolveWorkflowGateWithNote resolves a pending gate with a choice ID plus an optional note and actor, exposed to later steps as ${{ gate.note }} and ${{ gate.actor }}.
func (c *Client) ResolveWorkflowGateWithNote(ctx context.Context, runID, choice, note, actor string) error {
	return c.Call(ctx, protocol.MsgWorkflowGateResolveReq, protocol.WorkflowGateResolveRequest{RunID: runID, Choice: choice, Note: note, Actor: actor}, nil)
}
