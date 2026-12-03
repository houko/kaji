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

// SetAgentUsageLimit arms or cancels the continuation of an agent stopped by a usage limit, or continues it now.
func (c *Client) SetAgentUsageLimit(ctx context.Context, req protocol.AgentUsageLimitSetRequest) (protocol.AgentSnapshot, error) {
	var out protocol.AgentUsageLimitSetResponse
	err := c.Call(ctx, protocol.MsgAgentUsageLimitSetReq, req, &out)
	return out.Agent, err
}

// CreateSideChat starts a side chat beside an agent, sending its first question when one is given.
func (c *Client) CreateSideChat(ctx context.Context, req protocol.SideChatCreateRequest) (protocol.AgentSnapshot, error) {
	var out protocol.SideChatCreateResponse
	err := c.Call(ctx, protocol.MsgAgentSideChatCreateReq, req, &out)
	return out.Agent, err
}
