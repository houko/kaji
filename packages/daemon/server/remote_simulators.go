//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteSimulators starts and shuts down the simulators and emulators installed on this computer.
type RemoteSimulators interface {
	List(ctx context.Context) []protocol.RemoteSimulator
	// Set returns once the change is under way.
	Set(ctx context.Context, req protocol.RemoteSimulatorSetRequest) error
}

// handleRemoteSimulatorRPC serves the requests for simulators. They run programs on this computer for the remote desktop, so its switch counts for them too.
func (d *Daemon) handleRemoteSimulatorRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	reply, change := protocol.MsgRemoteSimulatorsResp, sm.Type == protocol.MsgRemoteSimulatorSetReq
	if change {
		reply = protocol.MsgRemoteSimulatorSetResp
	}
	if !d.cfgMgr.Config().RemoteDesktop {
		d.sendSessionReply(client, reply, sm.RequestID, nil, remotedesktop.ErrDisabled)
		return true
	}
	if d.simulators == nil {
		d.sendSessionReply(client, reply, sm.RequestID, protocol.RemoteSimulatorList{Simulators: []protocol.RemoteSimulator{}}, nil)
		return true
	}
	if change {
		var req protocol.RemoteSimulatorSetRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.simulators.Set(ctx, req)
		}
		if err != nil {
			d.sendSessionReply(client, reply, sm.RequestID, nil, err)
			return true
		}
	}
	d.sendSessionReply(client, reply, sm.RequestID, protocol.RemoteSimulatorList{Simulators: d.simulators.List(ctx)}, nil)
	return true
}
