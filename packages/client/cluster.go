package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ClusterStatus returns the daemons that share the host's address.
func (c *Client) ClusterStatus(ctx context.Context) (protocol.ClusterStatus, error) {
	var out protocol.ClusterStatus
	return out, c.Call(ctx, protocol.MsgClusterStatusReq, nil, &out)
}

// ClusterAction starts an action. It may replace the daemon that answers, so the connection can drop; follow ClusterStatus for the outcome.
func (c *Client) ClusterAction(ctx context.Context, req protocol.ClusterActionRequest) error {
	return c.Call(ctx, protocol.MsgClusterActionReq, req, nil)
}
