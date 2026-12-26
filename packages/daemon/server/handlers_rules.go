//go:build !js

package server

import (
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleRuleProposalRPC takes the rules a session proposed off it once the user decided about them. The rules themselves live with the client.
func (d *Daemon) handleRuleProposalRPC(client *wsClient, sm protocol.SessionMessage) bool {
	var req protocol.SessionRuleProposalResolveRequest
	if err := json.Unmarshal(sm.Data, &req); err != nil {
		d.sendSessionReply(client, protocol.MsgSessionRuleProposalResolveResp, sm.RequestID, nil, err)
		return true
	}
	ag, err := d.sessions.ResolveRuleProposal(req.SessionID, req.ProposalID)
	d.sendSessionReply(client, protocol.MsgSessionRuleProposalResolveResp, sm.RequestID, ag, err)
	return true
}
