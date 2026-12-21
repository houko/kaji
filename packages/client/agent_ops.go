package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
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

// SetAgentLimits changes an agent's own turn limits, cost cap or budget, or continues it once past the limit it stopped at.
func (c *Client) SetAgentLimits(ctx context.Context, req protocol.AgentLimitsSetRequest) (protocol.AgentSnapshot, error) {
	var out protocol.AgentLimitsSetResponse
	err := c.Call(ctx, protocol.MsgAgentLimitsSetReq, req, &out)
	return out.Agent, err
}

// CompactAgent compacts an agent's provider context, after its running turn when it is busy; Unsupported reports a provider that cannot compact natively. Handoff starts a fresh session seeded with the chat history instead.
func (c *Client) CompactAgent(ctx context.Context, req protocol.AgentCompactRequest) (protocol.AgentCompactResponse, error) {
	var out protocol.AgentCompactResponse
	err := c.Call(ctx, protocol.MsgAgentCompactReq, req, &out)
	return out, err
}

// SetAgentAutoCompact sets an agent's auto-compact override, or follows the daemon default again with a nil setting.
func (c *Client) SetAgentAutoCompact(ctx context.Context, req protocol.AgentAutoCompactSetRequest) (protocol.AgentSnapshot, error) {
	var out protocol.AgentAutoCompactSetResponse
	err := c.Call(ctx, protocol.MsgAgentAutoCompactSetReq, req, &out)
	return out.Agent, err
}

// CreateSideChat starts a side chat beside an agent, sending its first question when one is given.
func (c *Client) CreateSideChat(ctx context.Context, req protocol.SideChatCreateRequest) (protocol.AgentSnapshot, error) {
	var out protocol.SideChatCreateResponse
	err := c.Call(ctx, protocol.MsgAgentSideChatCreateReq, req, &out)
	return out.Agent, err
}

// SetAgentGoal sets or replaces an agent's goal.
func (c *Client) SetAgentGoal(ctx context.Context, req protocol.AgentGoalSetRequest) (protocol.AgentSnapshot, error) {
	var out protocol.AgentGoalResponse
	err := c.Call(ctx, protocol.MsgAgentGoalSetReq, req, &out)
	return out.Agent, err
}

// UpdateAgentGoal pauses or resumes an agent's goal or changes its objective or limits.
func (c *Client) UpdateAgentGoal(ctx context.Context, req protocol.AgentGoalUpdateRequest) (protocol.AgentSnapshot, error) {
	var out protocol.AgentGoalResponse
	err := c.Call(ctx, protocol.MsgAgentGoalUpdateReq, req, &out)
	return out.Agent, err
}

// ClearAgentGoal removes an agent's goal.
func (c *Client) ClearAgentGoal(ctx context.Context, agentID string) (protocol.AgentSnapshot, error) {
	var out protocol.AgentGoalResponse
	err := c.Call(ctx, protocol.MsgAgentGoalClearReq, protocol.AgentGoalClearRequest{AgentID: agentID}, &out)
	return out.Agent, err
}
