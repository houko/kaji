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
		items, err := d.agents.ListBackgroundWork(req.AgentID)
		d.sendSessionReply(client, protocol.MsgBackgroundWorkListResp, sm.RequestID, protocol.BackgroundWorkListResponse{AgentID: req.AgentID, Items: items}, err)
		return true

	case protocol.MsgBackgroundWorkStopReq:
		var req protocol.BackgroundWorkStopRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgBackgroundWorkStopResp, sm.RequestID, nil, err)
			return true
		}
		err := d.agents.StopBackgroundWork(ctx, req)
		d.sendSessionReply(client, protocol.MsgBackgroundWorkStopResp, sm.RequestID, protocol.BackgroundWorkStopResponse{AgentID: req.AgentID, ItemID: req.ItemID, Stopped: err == nil}, err)
		return true

	case protocol.MsgProviderSubagentsListReq:
		var req protocol.ProviderSubagentListRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProviderSubagentsListResp, sm.RequestID, nil, err)
			return true
		}
		subs, err := d.agents.ListProviderSubagents(req)
		d.sendSessionReply(client, protocol.MsgProviderSubagentsListResp, sm.RequestID, protocol.ProviderSubagentListResponse{ParentAgentID: req.ParentAgentID, Subagents: subs}, err)
		return true

	case protocol.MsgProviderSubagentTimelineReq:
		var req protocol.ProviderSubagentTimelineRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProviderSubagentTimelineResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.agents.FetchProviderSubagentTimeline(req)
		d.sendSessionReply(client, protocol.MsgProviderSubagentTimelineResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgProviderSubagentsDismissReq:
		var req protocol.ProviderSubagentDismissRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProviderSubagentsDismissResp, sm.RequestID, nil, err)
			return true
		}
		ag, err := d.agents.DismissProviderSubagents(req)
		d.sendSessionReply(client, protocol.MsgProviderSubagentsDismissResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgAgentDetachReq:
		var req protocol.DetachAgentRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentDetachResp, sm.RequestID, nil, err)
			return true
		}
		ag, err := d.agents.Detach(req.AgentID)
		d.sendSessionReply(client, protocol.MsgAgentDetachResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgArchiveFinishedSubagentsReq:
		var req protocol.ArchiveFinishedSubagentsRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgArchiveFinishedSubagentsResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.agents.ArchiveFinishedSubagents(req.ParentAgentID)
		d.sendSessionReply(client, protocol.MsgArchiveFinishedSubagentsResp, sm.RequestID, resp, err)
		return true
	}
	return false
}
