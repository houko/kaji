package client

import (
	"context"

	"github.com/yldm/kaji/pkg/protocol"
)

// ReloadAgent restarts an agent's provider session from its persistence handle.
func (c *Client) ReloadAgent(ctx context.Context, agentID string) (protocol.AgentReloadResponse, error) {
	var out protocol.AgentReloadResponse
	err := c.Call(ctx, protocol.MsgAgentReloadReq, protocol.AgentReloadRequest{AgentID: agentID}, &out)
	return out, err
}

// DetachAgent makes a subagent independent of its parent without stopping it.
func (c *Client) DetachAgent(ctx context.Context, agentID string) (protocol.AgentDetachResponse, error) {
	var out protocol.AgentDetachResponse
	err := c.Call(ctx, protocol.MsgAgentDetachReq, protocol.AgentDetachRequest{AgentID: agentID}, &out)
	return out, err
}
