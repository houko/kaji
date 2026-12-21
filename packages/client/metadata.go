package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Metadata generation ---

// GenerateCommitMessage asks the daemon's metadata model to draft a commit message for cwd's staged changes, or all uncommitted changes when nothing is staged.
func (c *Client) GenerateCommitMessage(ctx context.Context, cwd string) (string, error) {
	var out protocol.MetadataCommitMessageResponse
	err := c.Call(ctx, protocol.MsgMetadataCommitMessageReq, protocol.MetadataCommitMessageRequest{Cwd: cwd}, &out)
	return out.Message, err
}

// GeneratePullRequestText asks the daemon's metadata model to draft a pull request title and body from the diff against baseRef.
func (c *Client) GeneratePullRequestText(ctx context.Context, cwd, baseRef string) (protocol.MetadataPullRequestResponse, error) {
	var out protocol.MetadataPullRequestResponse
	err := c.Call(ctx, protocol.MsgMetadataPullRequestReq, protocol.MetadataPullRequestRequest{Cwd: cwd, BaseRef: baseRef}, &out)
	return out, err
}

// RegenerateAgentTitle asks the daemon's metadata model for a new agent title from its first prompt and reply. A user-set title is replaced only with force.
func (c *Client) RegenerateAgentTitle(ctx context.Context, agentID string, force bool) (protocol.AgentSnapshot, error) {
	var out protocol.AgentSnapshot
	err := c.Call(ctx, protocol.MsgAgentTitleRegenerateReq, protocol.AgentTitleRegenerateRequest{AgentID: agentID, Force: force}, &out)
	return out, err
}

// RegenerateWorkspaceTitle asks the daemon's metadata model for a new workspace title from its first prompt; the branch keeps its name. A user-set title is replaced only with force.
func (c *Client) RegenerateWorkspaceTitle(ctx context.Context, workspaceID string, force bool) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceTitleRegenerateReq, protocol.WorkspaceTitleRegenerateRequest{WorkspaceID: workspaceID, Force: force}, &out)
	return out, err
}
