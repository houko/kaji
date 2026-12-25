package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListBackgroundWork returns a session's live background work (background shells, monitors, heartbeats).
func (c *Client) ListBackgroundWork(ctx context.Context, sessionID string) (protocol.BackgroundWorkListResponse, error) {
	var out protocol.BackgroundWorkListResponse
	err := c.Call(ctx, protocol.MsgBackgroundWorkListReq, protocol.BackgroundWorkListRequest{SessionID: sessionID}, &out)
	return out, err
}

// StopBackgroundWork stops one background work item; stopToken must be the token from the item being stopped.
func (c *Client) StopBackgroundWork(ctx context.Context, sessionID, itemID, stopToken string) (protocol.BackgroundWorkStopResponse, error) {
	var out protocol.BackgroundWorkStopResponse
	err := c.Call(ctx, protocol.MsgBackgroundWorkStopReq, protocol.BackgroundWorkStopRequest{SessionID: sessionID, ItemID: itemID, StopToken: stopToken}, &out)
	return out, err
}

// ListProviderSubagents returns the provider-native subagents under a parent session.
func (c *Client) ListProviderSubagents(ctx context.Context, parentSessionID string, includeDismissed bool) (protocol.ProviderSubagentListResponse, error) {
	var out protocol.ProviderSubagentListResponse
	err := c.Call(ctx, protocol.MsgProviderSubagentsListReq, protocol.ProviderSubagentListRequest{ParentSessionID: parentSessionID, IncludeDismissed: includeDismissed}, &out)
	return out, err
}

// FetchProviderSubagentTimeline pages a provider subagent's own transcript.
func (c *Client) FetchProviderSubagentTimeline(ctx context.Context, req protocol.ProviderSubagentTimelineRequest) (protocol.ProviderSubagentTimelineResponse, error) {
	var out protocol.ProviderSubagentTimelineResponse
	err := c.Call(ctx, protocol.MsgProviderSubagentTimelineReq, req, &out)
	return out, err
}

// DismissProviderSubagents hides finished provider subagents from the parent's subagent track.
func (c *Client) DismissProviderSubagents(ctx context.Context, parentSessionID string, subagentIDs []string) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgProviderSubagentsDismissReq, protocol.ProviderSubagentDismissRequest{ParentSessionID: parentSessionID, SubagentIDs: subagentIDs}, &out)
	return out, err
}

// DetachSession turns a child session into a standalone session.
func (c *Client) DetachSession(ctx context.Context, sessionID string) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgSessionDetachReq, protocol.DetachSessionRequest{SessionID: sessionID}, &out)
	return out, err
}

// ArchiveFinishedSubagents archives finished child sessions and dismisses finished provider subagents of a parent.
func (c *Client) ArchiveFinishedSubagents(ctx context.Context, parentSessionID string) (protocol.ArchiveFinishedSubagentsResponse, error) {
	var out protocol.ArchiveFinishedSubagentsResponse
	err := c.Call(ctx, protocol.MsgArchiveFinishedSubagentsReq, protocol.ArchiveFinishedSubagentsRequest{ParentSessionID: parentSessionID}, &out)
	return out, err
}
