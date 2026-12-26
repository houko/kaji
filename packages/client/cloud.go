package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// CloudStatus lists the cloud providers and nodes of the daemon.
func (c *Client) CloudStatus(ctx context.Context) (protocol.CloudStatus, error) {
	var out protocol.CloudStatus
	return out, c.Call(ctx, protocol.MsgCloudStatusReq, nil, &out)
}

// CloudLogin stores a provider's credentials on the daemon.
func (c *Client) CloudLogin(ctx context.Context, req protocol.CloudLoginRequest) error {
	return c.Call(ctx, protocol.MsgCloudLoginReq, req, nil)
}

// CloudLogout makes the daemon forget a provider's credentials.
func (c *Client) CloudLogout(ctx context.Context, req protocol.CloudLogoutRequest) error {
	return c.Call(ctx, protocol.MsgCloudLogoutReq, req, nil)
}

// CloudQuote prices a node and creates nothing.
func (c *Client) CloudQuote(ctx context.Context, req protocol.CloudQuoteRequest) (protocol.CloudQuote, error) {
	var out protocol.CloudQuote
	return out, c.Call(ctx, protocol.MsgCloudQuoteReq, req, &out)
}

// CloudApprove accepts the price of a quote and creates its node.
func (c *Client) CloudApprove(ctx context.Context, req protocol.CloudApproveRequest) (protocol.CloudNode, error) {
	var out protocol.CloudNode
	return out, c.Call(ctx, protocol.MsgCloudApproveReq, req, &out)
}

// CloudDestroy destroys a node.
func (c *Client) CloudDestroy(ctx context.Context, req protocol.CloudDestroyRequest) error {
	return c.Call(ctx, protocol.MsgCloudDestroyReq, req, nil)
}
