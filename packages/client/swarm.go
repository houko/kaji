package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SwarmStatus lists the swarms at work on the daemon, oldest first (ServerFeatures.SwarmStatus).
func (c *Client) SwarmStatus(ctx context.Context) ([]protocol.SwarmInfo, error) {
	var out protocol.SwarmStatusResponse
	err := c.Call(ctx, protocol.MsgSwarmStatusReq, struct{}{}, &out)
	return out.Swarms, err
}

// SwarmEvents reads one page of the swarm log, newest first (ServerFeatures.SwarmStatus).
func (c *Client) SwarmEvents(ctx context.Context, req protocol.SwarmEventsRequest) ([]protocol.SwarmEvent, error) {
	var out protocol.SwarmEventsResponse
	err := c.Call(ctx, protocol.MsgSwarmEventsReq, req, &out)
	return out.Events, err
}
