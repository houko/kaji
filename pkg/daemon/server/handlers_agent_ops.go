//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm/kaji/pkg/protocol"
)

// handleAgentOpsRPC implements agent lifecycle RPCs used by `kaji agent reload` and `kaji agent detach`.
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

	case protocol.MsgAgentDetachReq:
		var req protocol.AgentDetachRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentDetachResp, sm.RequestID, nil, err)
			return true
		}
		snap, prev, err := d.agents.Detach(req.AgentID)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgAgentDetachResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgAgentDetachResp, sm.RequestID, protocol.AgentDetachResponse{Agent: snap, PreviousParentAgentID: prev}, nil)
		return true
	}
	return false
}
