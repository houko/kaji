package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListBackgroundWork returns an agent's live background work (background shells, monitors, heartbeats).
func (c *Client) ListBackgroundWork(ctx context.Context, agentID string) (protocol.BackgroundWorkListResponse, error) {
	var out protocol.BackgroundWorkListResponse
	err := c.Call(ctx, protocol.MsgBackgroundWorkListReq, protocol.BackgroundWorkListRequest{AgentID: agentID}, &out)
	return out, err
}

// StopBackgroundWork stops one background work item; stopToken must be the token from the item being stopped.
func (c *Client) StopBackgroundWork(ctx context.Context, agentID, itemID, stopToken string) (protocol.BackgroundWorkStopResponse, error) {
	var out protocol.BackgroundWorkStopResponse
	err := c.Call(ctx, protocol.MsgBackgroundWorkStopReq, protocol.BackgroundWorkStopRequest{AgentID: agentID, ItemID: itemID, StopToken: stopToken}, &out)
	return out, err
}

// ListProviderSubagents returns the provider-native subagents under a parent agent.
func (c *Client) ListProviderSubagents(ctx context.Context, parentAgentID string, includeDismissed bool) (protocol.ProviderSubagentListResponse, error) {
	var out protocol.ProviderSubagentListResponse
	err := c.Call(ctx, protocol.MsgProviderSubagentsListReq, protocol.ProviderSubagentListRequest{ParentAgentID: parentAgentID, IncludeDismissed: includeDismissed}, &out)
	return out, err
}

// FetchProviderSubagentTimeline pages a provider subagent's own transcript.
func (c *Client) FetchProviderSubagentTimeline(ctx context.Context, req protocol.ProviderSubagentTimelineRequest) (protocol.ProviderSubagentTimelineResponse, error) {
	var out protocol.ProviderSubagentTimelineResponse
	err := c.Call(ctx, protocol.MsgProviderSubagentTimelineReq, req, &out)
	return out, err
}

// DismissProviderSubagents hides finished provider subagents from the parent's subagent track.
func (c *Client) DismissProviderSubagents(ctx context.Context, parentAgentID string, subagentIDs []string) (protocol.AgentSnapshot, error) {
	var out protocol.AgentSnapshot
	err := c.Call(ctx, protocol.MsgProviderSubagentsDismissReq, protocol.ProviderSubagentDismissRequest{ParentAgentID: parentAgentID, SubagentIDs: subagentIDs}, &out)
	return out, err
}

// DetachAgent turns a child agent into a standalone agent.
func (c *Client) DetachAgent(ctx context.Context, agentID string) (protocol.AgentSnapshot, error) {
	var out protocol.AgentSnapshot
	err := c.Call(ctx, protocol.MsgAgentDetachReq, protocol.DetachAgentRequest{AgentID: agentID}, &out)
	return out, err
}

// ArchiveFinishedSubagents archives finished child agents and dismisses finished provider subagents of a parent.
func (c *Client) ArchiveFinishedSubagents(ctx context.Context, parentAgentID string) (protocol.ArchiveFinishedSubagentsResponse, error) {
	var out protocol.ArchiveFinishedSubagentsResponse
	err := c.Call(ctx, protocol.MsgArchiveFinishedSubagentsReq, protocol.ArchiveFinishedSubagentsRequest{ParentAgentID: parentAgentID}, &out)
	return out, err
}
