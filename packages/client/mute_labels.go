package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetWorkspaceMute mutes a workspace's notifications until a time or indefinitely, or unmutes it, and returns the saved workspace.
func (c *Client) SetWorkspaceMute(ctx context.Context, req protocol.WorkspaceMuteRequest) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceMuteSetReq, req, &out)
	return out, err
}

// SetSessionMute mutes one session's notifications until a time or indefinitely, or unmutes it, and returns the saved session.
func (c *Client) SetSessionMute(ctx context.Context, req protocol.SessionMuteRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgSessionMuteSetReq, req, &out)
	return out, err
}

// SetWorkspaceColor tints a workspace with a palette colour ("" clears it) and returns the saved workspace.
func (c *Client) SetWorkspaceColor(ctx context.Context, req protocol.WorkspaceColorRequest) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceColorSetReq, req, &out)
	return out, err
}

// EditWorkspaceLabels adds and removes a workspace's labels by name, creating the labels an added name needs.
func (c *Client) EditWorkspaceLabels(ctx context.Context, req protocol.WorkspaceLabelsEditRequest) (protocol.WorkspaceLabelsEditResponse, error) {
	var out protocol.WorkspaceLabelsEditResponse
	err := c.Call(ctx, protocol.MsgWorkspaceLabelsEditReq, req, &out)
	return out, err
}
