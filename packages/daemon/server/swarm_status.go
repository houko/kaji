//go:build !js

package server

import (
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleSwarmRPC serves swarm.*, which only reads.
func (d *Daemon) handleSwarmRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgSwarmStatusReq:
		d.sendSessionReply(client, protocol.MsgSwarmStatusResp, sm.RequestID, protocol.SwarmStatusResponse{Swarms: d.sessions.SwarmStatus()}, nil)
	case protocol.MsgSwarmEventsReq:
		var req protocol.SwarmEventsRequest
		var res protocol.SwarmEventsResponse
		// A filter that does not parse must not pass for no filter.
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			res.Events, err = d.sessions.SwarmEvents(req)
		}
		d.sendSessionReply(client, protocol.MsgSwarmEventsResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}
