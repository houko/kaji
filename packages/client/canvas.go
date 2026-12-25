package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WatchCanvas starts the frames of a session's canvas, which arrive as canvas.frame events through EventHandlers.OnEvent. Watching again starts over with the whole picture.
func (c *Client) WatchCanvas(ctx context.Context, sessionID string) error {
	return c.Call(ctx, protocol.MsgCanvasWatchReq, protocol.CanvasRequest{SessionID: sessionID}, nil)
}

// UnwatchCanvas ends the frames of a session's canvas.
func (c *Client) UnwatchCanvas(ctx context.Context, sessionID string) error {
	return c.Call(ctx, protocol.MsgCanvasUnwatchReq, protocol.CanvasRequest{SessionID: sessionID}, nil)
}
