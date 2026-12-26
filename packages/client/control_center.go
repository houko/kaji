package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ControlStatus returns the hosts, sessions and tasks that the daemon knows as the control center.
func (c *Client) ControlStatus(ctx context.Context) (protocol.ControlStatus, error) {
	var out protocol.ControlStatus
	err := c.Call(ctx, protocol.MsgControlStatusReq, nil, &out)
	return out, err
}

// ControlSessions returns everything known of the sessions that req chooses, on the daemon and the hosts it is the control center of.
func (c *Client) ControlSessions(ctx context.Context, req protocol.ControlSessionsRequest) (protocol.ControlSessionsResponse, error) {
	var out protocol.ControlSessionsResponse
	err := c.Call(ctx, protocol.MsgControlSessionsReq, req, &out)
	return out, err
}

// RegisterControlTask registers a task with the control center, which starts a session for it unless its key has one.
func (c *Client) RegisterControlTask(ctx context.Context, req protocol.ControlTaskRegisterRequest) (protocol.ControlTaskRegisterResponse, error) {
	var out protocol.ControlTaskRegisterResponse
	err := c.Call(ctx, protocol.MsgControlTaskRegisterReq, req, &out)
	return out, err
}

// ControlDigest returns the control center's digest as it is now, and has it sent to the webhook too when send is set.
func (c *Client) ControlDigest(ctx context.Context, send bool) (protocol.ControlDigest, error) {
	var out protocol.ControlDigest
	err := c.Call(ctx, protocol.MsgControlDigestReq, protocol.ControlDigestRequest{Send: send}, &out)
	return out, err
}

// TestControlWebhook has the control center post a sample event of the type to its webhook, and returns what the receiver answered. An empty type is protocol.HookControlTest.
func (c *Client) TestControlWebhook(ctx context.Context, eventType string) (protocol.ControlTestResponse, error) {
	var out protocol.ControlTestResponse
	err := c.Call(ctx, protocol.MsgControlTestReq, protocol.ControlTestRequest{Type: eventType}, &out)
	return out, err
}

// ControlPages returns where the daemon's control and status pages can be opened.
func (c *Client) ControlPages(ctx context.Context) (protocol.ControlPages, error) {
	var out protocol.ControlPages
	err := c.Call(ctx, protocol.MsgControlPagesReq, nil, &out)
	return out, err
}

// CreateControlLink creates an expiring credential that can only read the control and status pages, and returns its one-time token.
func (c *Client) CreateControlLink(ctx context.Context, req protocol.CreateControlLinkRequest) (protocol.CreateControlLinkResponse, error) {
	var out protocol.CreateControlLinkResponse
	err := c.Call(ctx, protocol.MsgControlLinkCreateReq, req, &out)
	return out, err
}
