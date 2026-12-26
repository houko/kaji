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
