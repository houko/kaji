//go:build !js

package server

import (
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleSkillsSessionRPC serves the bundled orchestration skill installer (Paseo's agent.skills.* RPCs).
func (d *Daemon) handleSkillsSessionRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgAgentSkillsStatusReq:
		snap, err := d.skills.Status()
		d.sendSessionReply(client, protocol.MsgAgentSkillsStatusResp, sm.RequestID, snap, err)
		return true

	case protocol.MsgAgentSkillsSaveReq:
		var req protocol.AgentSkillsSaveRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentSkillsSaveResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.skills.Save(req)
		d.sendSessionReply(client, protocol.MsgAgentSkillsSaveResp, sm.RequestID, snap, err)
		return true

	case protocol.MsgAgentSkillsReconcileReq:
		snap, err := d.skills.Reconcile()
		d.sendSessionReply(client, protocol.MsgAgentSkillsReconcileResp, sm.RequestID, snap, err)
		return true

	case protocol.MsgAgentSkillsUninstallReq:
		snap, err := d.skills.Uninstall()
		d.sendSessionReply(client, protocol.MsgAgentSkillsUninstallResp, sm.RequestID, snap, err)
		return true
	}
	return false
}
