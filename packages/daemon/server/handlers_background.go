//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleBackgroundWorkRPC serves agent worker, background work, provider subagent, and subagent management RPCs.
func (d *Daemon) handleBackgroundWorkRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	if d.handleAgentWorkerRPC(client, sm) {
		return true
	}
	switch sm.Type {
	case protocol.MsgBackgroundWorkListReq:
		var req protocol.BackgroundWorkListRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgBackgroundWorkListResp, sm.RequestID, nil, err)
			return true
		}
		items, err := d.sessions.ListBackgroundWork(req.SessionID)
		d.sendSessionReply(client, protocol.MsgBackgroundWorkListResp, sm.RequestID, protocol.BackgroundWorkListResponse{SessionID: req.SessionID, Items: items}, err)
		return true

	case protocol.MsgBackgroundWorkStopReq:
		var req protocol.BackgroundWorkStopRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgBackgroundWorkStopResp, sm.RequestID, nil, err)
			return true
		}
		err := d.sessions.StopBackgroundWork(ctx, req)
		d.sendSessionReply(client, protocol.MsgBackgroundWorkStopResp, sm.RequestID, protocol.BackgroundWorkStopResponse{SessionID: req.SessionID, ItemID: req.ItemID, Stopped: err == nil}, err)
		return true

	case protocol.MsgProviderSubagentsListReq:
		var req protocol.ProviderSubagentListRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProviderSubagentsListResp, sm.RequestID, nil, err)
			return true
		}
		subs, err := d.sessions.ListProviderSubagents(req)
		d.sendSessionReply(client, protocol.MsgProviderSubagentsListResp, sm.RequestID, protocol.ProviderSubagentListResponse{ParentSessionID: req.ParentSessionID, Subagents: subs}, err)
		return true

	case protocol.MsgProviderSubagentTimelineReq:
		var req protocol.ProviderSubagentTimelineRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProviderSubagentTimelineResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.sessions.FetchProviderSubagentTimeline(req)
		d.sendSessionReply(client, protocol.MsgProviderSubagentTimelineResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgProviderSubagentsDismissReq:
		var req protocol.ProviderSubagentDismissRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProviderSubagentsDismissResp, sm.RequestID, nil, err)
			return true
		}
		ag, err := d.sessions.DismissProviderSubagents(req)
		d.sendSessionReply(client, protocol.MsgProviderSubagentsDismissResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgSessionDetachReq:
		var req protocol.DetachSessionRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionDetachResp, sm.RequestID, nil, err)
			return true
		}
		ag, err := d.sessions.Detach(req.SessionID)
		d.sendSessionReply(client, protocol.MsgSessionDetachResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgArchiveFinishedSubagentsReq:
		var req protocol.ArchiveFinishedSubagentsRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgArchiveFinishedSubagentsResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.sessions.ArchiveFinishedSubagents(req.ParentSessionID)
		d.sendSessionReply(client, protocol.MsgArchiveFinishedSubagentsResp, sm.RequestID, resp, err)
		return true
	}
	return false
}
