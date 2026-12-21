package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReadAgent answers a question from another agent's conversation (read_agent); req.AgentID may name an agent on a connected host as serverId/agentId.
func (c *Client) ReadAgent(ctx context.Context, req protocol.AgentReadRequest) (protocol.AgentReadResult, error) {
	var out protocol.AgentReadResult
	err := c.Call(ctx, protocol.MsgAgentReadReq, req, &out)
	return out, err
}
