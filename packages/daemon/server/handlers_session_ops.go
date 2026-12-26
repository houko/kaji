//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleSessionOpsRPC implements session lifecycle RPCs used by `kaji session reload`, `kaji session resume`, `kaji session goal`, `kaji session limits` and `kaji session compact`, usage-limit continuations, turn limits, compaction settings and side chats; detach is served by the background/subagent handlers.
func (d *Daemon) handleSessionOpsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgSessionReloadReq:
		var req protocol.SessionReloadRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionReloadResp, sm.RequestID, nil, err)
			return true
		}
		snap, size, err := d.sessions.Reload(ctx, req.SessionID)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgSessionReloadResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgSessionReloadResp, sm.RequestID, protocol.SessionReloadResponse{Session: snap, TimelineSize: size}, nil)
		return true
	case protocol.MsgSessionUsageLimitSetReq:
		var req protocol.SessionUsageLimitSetRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionUsageLimitSetResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.sessions.SetUsageLimit(req)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgSessionUsageLimitSetResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgSessionUsageLimitSetResp, sm.RequestID, protocol.SessionUsageLimitSetResponse{Session: snap}, nil)
		return true
	case protocol.MsgSessionLimitsSetReq:
		var req protocol.SessionLimitsSetRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionLimitsSetResp, sm.RequestID, nil, err)
			return true
		}
		// Clients act for the user, who may change any session's limits; sessions change their descendants' through set_session_limits.
		snap, err := d.sessions.SetLimits(req, "")
		if err != nil {
			d.sendSessionReply(client, protocol.MsgSessionLimitsSetResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgSessionLimitsSetResp, sm.RequestID, protocol.SessionLimitsSetResponse{Session: snap}, nil)
		return true
	case protocol.MsgSessionCompactReq:
		var req protocol.SessionCompactRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionCompactResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.sessions.Compact(req)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgSessionCompactResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgSessionCompactResp, sm.RequestID, resp, nil)
		return true
	case protocol.MsgSessionAutoCompactSetReq:
		var req protocol.SessionAutoCompactSetRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionAutoCompactSetResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.sessions.SetSessionAutoCompact(req)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgSessionAutoCompactSetResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgSessionAutoCompactSetResp, sm.RequestID, protocol.SessionAutoCompactSetResponse{Session: snap}, nil)
		return true
	case protocol.MsgSessionPermissionRuleRemoveReq:
		var req protocol.PermissionRuleRemoveRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionPermissionRuleRemoveResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.sessions.RemovePermissionRule(req)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgSessionPermissionRuleRemoveResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgSessionPermissionRuleRemoveResp, sm.RequestID, protocol.PermissionRuleRemoveResponse{Session: snap}, nil)
		return true
	case protocol.MsgSessionLaterAddReq:
		var req protocol.LaterAddRequest
		err := json.Unmarshal(sm.Data, &req)
		var snap protocol.SessionSnapshot
		if err == nil {
			snap, err = d.sessions.AddLater(req)
		}
		if err != nil {
			d.sendSessionReply(client, protocol.MsgSessionLaterAddResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgSessionLaterAddResp, sm.RequestID, protocol.LaterResponse{Session: snap}, nil)
		return true
	case protocol.MsgSessionLaterChangeReq:
		var req protocol.LaterChangeRequest
		err := json.Unmarshal(sm.Data, &req)
		var snap protocol.SessionSnapshot
		if err == nil {
			snap, err = d.sessions.ChangeLater(req)
		}
		if err != nil {
			d.sendSessionReply(client, protocol.MsgSessionLaterChangeResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgSessionLaterChangeResp, sm.RequestID, protocol.LaterResponse{Session: snap}, nil)
		return true
	case protocol.MsgSessionSideChatCreateReq:
		var req protocol.SideChatCreateRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionSideChatCreateResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.sessions.CreateSideChat(req)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgSessionSideChatCreateResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgSessionSideChatCreateResp, sm.RequestID, protocol.SideChatCreateResponse{Session: snap}, nil)
		d.wakeOnUserInput(snap, nil, req.Prompt)
		return true
	case protocol.MsgSessionGoalSetReq:
		var req protocol.SessionGoalSetRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionGoalSetResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.sessions.SetGoal(req)
		d.replyGoal(client, protocol.MsgSessionGoalSetResp, sm.RequestID, snap, err)
		return true
	case protocol.MsgSessionGoalUpdateReq:
		var req protocol.SessionGoalUpdateRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionGoalUpdateResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.sessions.UpdateGoal(req)
		d.replyGoal(client, protocol.MsgSessionGoalUpdateResp, sm.RequestID, snap, err)
		return true
	case protocol.MsgSessionProgressReportReq:
		var req protocol.SessionProgressReport
		var res protocol.SessionProgressResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			res.Session, err = d.sessions.ReportProgress(req)
		}
		d.sendSessionReply(client, protocol.MsgSessionProgressReportResp, sm.RequestID, res, err)
		return true
	case protocol.MsgSessionGoalClearReq:
		var req protocol.SessionGoalClearRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionGoalClearResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.sessions.ClearGoal(req.SessionID)
		d.replyGoal(client, protocol.MsgSessionGoalClearResp, sm.RequestID, snap, err)
		return true
	}
	return false
}

// replyGoal answers a goal request with the session after the change, or the error.
func (d *Daemon) replyGoal(client *wsClient, respType, requestID string, snap protocol.SessionSnapshot, err error) {
	if err != nil {
		d.sendSessionReply(client, respType, requestID, nil, err)
		return
	}
	d.sendSessionReply(client, respType, requestID, protocol.SessionGoalResponse{Session: snap}, nil)
}
