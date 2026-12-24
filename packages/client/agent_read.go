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

// AgentBrief returns what Kaji told agent agentID at its start, besides its task rules.
func (c *Client) AgentBrief(ctx context.Context, agentID string) (protocol.AgentBrief, error) {
	var out protocol.AgentBrief
	err := c.Call(ctx, protocol.MsgAgentBriefReq, protocol.AgentBriefRequest{AgentID: agentID}, &out)
	return out, err
}
