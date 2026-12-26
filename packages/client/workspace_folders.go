package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetWorkspaceFolders replaces the further folders of a workspace and returns the saved workspace.
func (c *Client) SetWorkspaceFolders(ctx context.Context, req protocol.WorkspaceFoldersRequest) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceFoldersSetReq, req, &out)
	return out, err
}
