package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RegisterBrowserHost advertises this client as a browser host for the browser_* session tools; the daemon forgets it when the connection closes.
func (c *Client) RegisterBrowserHost(ctx context.Context, reg protocol.BrowserHostRegistration) (protocol.BrowserHostRegisterResponse, error) {
	var out protocol.BrowserHostRegisterResponse
	err := c.Call(ctx, protocol.MsgBrowserHostRegisterReq, reg, &out)
	return out, err
}

// SendBrowserAutomationResponse answers a browser automation request pushed through EventHandlers.OnBrowserAutomation.
func (c *Client) SendBrowserAutomationResponse(ctx context.Context, resp protocol.BrowserAutomationResponse) error {
	return c.Call(ctx, protocol.MsgBrowserAutomationResultReq, resp, nil)
}
