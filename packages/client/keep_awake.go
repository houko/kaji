package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// KeepAwake returns the daemon's keep-awake mode and whether it holds its host's sleep assertion now.
func (c *Client) KeepAwake(ctx context.Context) (protocol.KeepAwakeStatus, error) {
	var out protocol.KeepAwakeStatus
	return out, c.Call(ctx, protocol.MsgKeepAwakeGetReq, nil, &out)
}

// SetKeepAwake persists the daemon's keep-awake mode (off, on or session) and applies it at once.
func (c *Client) SetKeepAwake(ctx context.Context, mode protocol.KeepAwakeMode) (protocol.KeepAwakeStatus, error) {
	var out protocol.KeepAwakeStatus
	return out, c.Call(ctx, protocol.MsgKeepAwakeSetReq, protocol.KeepAwakeSetRequest{Mode: mode}, &out)
}
