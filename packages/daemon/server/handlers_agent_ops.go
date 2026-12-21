//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleAgentOpsRPC implements agent lifecycle RPCs used by `kaji agent reload`, `kaji agent resume`, `kaji agent goal`, `kaji agent limits` and `kaji agent compact`, usage-limit continuations, turn limits, compaction settings and side chats; detach is served by the background/subagent handlers.
func (d *Daemon) handleAgentOpsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgAgentReloadReq:
		var req protocol.AgentReloadRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentReloadResp, sm.RequestID, nil, err)
			return true
		}
		snap, size, err := d.agents.Reload(ctx, req.AgentID)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgAgentReloadResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgAgentReloadResp, sm.RequestID, protocol.AgentReloadResponse{Agent: snap, TimelineSize: size}, nil)
		return true
	case protocol.MsgAgentUsageLimitSetReq:
		var req protocol.AgentUsageLimitSetRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentUsageLimitSetResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.agents.SetUsageLimit(req)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgAgentUsageLimitSetResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgAgentUsageLimitSetResp, sm.RequestID, protocol.AgentUsageLimitSetResponse{Agent: snap}, nil)
		return true
	case protocol.MsgAgentLimitsSetReq:
		var req protocol.AgentLimitsSetRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentLimitsSetResp, sm.RequestID, nil, err)
			return true
		}
		// Clients act for the user, who may change any agent's limits; agents change their descendants' through set_agent_limits.
		snap, err := d.agents.SetLimits(req, "")
		if err != nil {
			d.sendSessionReply(client, protocol.MsgAgentLimitsSetResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgAgentLimitsSetResp, sm.RequestID, protocol.AgentLimitsSetResponse{Agent: snap}, nil)
		return true
	case protocol.MsgAgentCompactReq:
		var req protocol.AgentCompactRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentCompactResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.agents.Compact(req)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgAgentCompactResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgAgentCompactResp, sm.RequestID, resp, nil)
		return true
	case protocol.MsgAgentAutoCompactSetReq:
		var req protocol.AgentAutoCompactSetRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentAutoCompactSetResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.agents.SetAgentAutoCompact(req)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgAgentAutoCompactSetResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgAgentAutoCompactSetResp, sm.RequestID, protocol.AgentAutoCompactSetResponse{Agent: snap}, nil)
		return true
	case protocol.MsgAgentSideChatCreateReq:
		var req protocol.SideChatCreateRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentSideChatCreateResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.agents.CreateSideChat(req)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgAgentSideChatCreateResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgAgentSideChatCreateResp, sm.RequestID, protocol.SideChatCreateResponse{Agent: snap}, nil)
		d.wakeOnUserInput(snap, nil, req.Prompt)
		return true
	case protocol.MsgAgentGoalSetReq:
		var req protocol.AgentGoalSetRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentGoalSetResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.agents.SetGoal(req)
		d.replyGoal(client, protocol.MsgAgentGoalSetResp, sm.RequestID, snap, err)
		return true
	case protocol.MsgAgentGoalUpdateReq:
		var req protocol.AgentGoalUpdateRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentGoalUpdateResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.agents.UpdateGoal(req)
		d.replyGoal(client, protocol.MsgAgentGoalUpdateResp, sm.RequestID, snap, err)
		return true
	case protocol.MsgAgentGoalClearReq:
		var req protocol.AgentGoalClearRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentGoalClearResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.agents.ClearGoal(req.AgentID)
		d.replyGoal(client, protocol.MsgAgentGoalClearResp, sm.RequestID, snap, err)
		return true
	}
	return false
}

// replyGoal answers a goal request with the agent after the change, or the error.
func (d *Daemon) replyGoal(client *wsClient, respType, requestID string, snap protocol.AgentSnapshot, err error) {
	if err != nil {
		d.sendSessionReply(client, respType, requestID, nil, err)
		return
	}
	d.sendSessionReply(client, respType, requestID, protocol.AgentGoalResponse{Agent: snap}, nil)
}
