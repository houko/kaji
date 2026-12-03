//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm/kaji/pkg/protocol"
)

// handleAgentOpsRPC implements agent lifecycle RPCs used by `kaji agent reload` and `kaji agent resume`, usage-limit continuations and side chats; detach is served by the background/subagent handlers.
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
	}
	return false
}
