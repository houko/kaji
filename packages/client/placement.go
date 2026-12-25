package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// HostLoad returns the live load of the daemon.
func (c *Client) HostLoad(ctx context.Context) (protocol.HostLoad, error) {
	var out protocol.HostLoad
	return out, c.Call(ctx, protocol.MsgHostLoadReq, nil, &out)
}

// PlacementStatus lists the hosts that the daemon places new work on, with their live load.
func (c *Client) PlacementStatus(ctx context.Context) (protocol.PlacementStatus, error) {
	var out protocol.PlacementStatus
	return out, c.Call(ctx, protocol.MsgPlacementStatusReq, nil, &out)
}
