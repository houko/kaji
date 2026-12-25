package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ShipWorkspace ships a workspace through its delivery policy's prompt, or with req.DryRun only resolves the target and the session for a confirmation.
func (c *Client) ShipWorkspace(ctx context.Context, req protocol.WorkspaceShipRequest) (protocol.WorkspaceShipResponse, error) {
	var out protocol.WorkspaceShipResponse
	err := c.Call(ctx, protocol.MsgWorkspaceShipReq, req, &out)
	return out, err
}

// RestackWorkspace asks the workspace's session to rewrite its branch's commits while the daemon checks that the final tree stays the same.
func (c *Client) RestackWorkspace(ctx context.Context, req protocol.WorkspaceRestackRequest) (protocol.WorkspaceRestackResponse, error) {
	var out protocol.WorkspaceRestackResponse
	err := c.Call(ctx, protocol.MsgWorkspaceRestackReq, req, &out)
	return out, err
}

// ResolveRestack resets a restack whose final tree changed to the old head, or keeps the rewrite.
func (c *Client) ResolveRestack(ctx context.Context, req protocol.WorkspaceRestackResolveRequest) (protocol.Restack, error) {
	var out protocol.Restack
	err := c.Call(ctx, protocol.MsgWorkspaceRestackResolveReq, req, &out)
	return out, err
}
