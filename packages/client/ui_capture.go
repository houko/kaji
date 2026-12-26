package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RegisterUIHost offers pictures of this client's window to `kaji ui screenshot`; the daemon forgets it when the connection closes.
func (c *Client) RegisterUIHost(ctx context.Context, reg protocol.UIHostRegistration) error {
	return c.Call(ctx, protocol.MsgUIHostRegisterReq, reg, nil)
}

// SendUICaptureResult answers a command pushed through EventHandlers.OnUICapture.
func (c *Client) SendUICaptureResult(ctx context.Context, res protocol.UICaptureResult) error {
	return c.Call(ctx, protocol.MsgUICaptureResultReq, res, nil)
}

// CaptureUI asks a desktop app on the daemon's computer for a picture of its window.
func (c *Client) CaptureUI(ctx context.Context, req protocol.UICaptureRequest) (protocol.UICapture, error) {
	var out protocol.UICapture
	err := c.Call(ctx, protocol.MsgUICaptureReq, req, &out)
	return out, err
}
