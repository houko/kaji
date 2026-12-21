package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetWorkspaceSnooze snoozes a workspace until a time or until woken, or wakes it, and returns the saved workspace.
func (c *Client) SetWorkspaceSnooze(ctx context.Context, req protocol.WorkspaceSnoozeRequest) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceSnoozeReq, req, &out)
	return out, err
}
