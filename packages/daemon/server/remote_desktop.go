//go:build !js

package server

import (
	"encoding/json"
	"strings"

	"github.com/coder/websocket"

	"github.com/yldm/kaji/packages/daemon/remotedesktop"
	"github.com/yldm/kaji/packages/protocol"
)

// startRemoteDesktop creates the remote desktop service over the OS backend; d.opts.RemoteDesktopBackend replaces it in tests.
func (d *Daemon) startRemoteDesktop() {
	backend := d.opts.RemoteDesktopBackend
	if backend == nil {
		backend = remotedesktop.NewBackend()
	}
	d.remoteDesktop = remotedesktop.New(remotedesktop.Options{
		Backend: backend,
		Enabled: func() bool { return d.cfgMgr.Config().RemoteDesktop },
		SessionsChanged: func(sessions []protocol.RemoteDesktopSession) {
			d.broadcastSessionEvent(protocol.MsgRemoteDesktopSessionsEvent, protocol.RemoteDesktopStatus{Enabled: d.cfgMgr.Config().RemoteDesktop, Sessions: sessions})
		},
	})
}

// remoteDesktopConfigChanged ends every stream once the host turns remote desktop off.
func (d *Daemon) remoteDesktopConfigChanged(cfg protocol.DaemonConfig) {
	if !cfg.RemoteDesktop {
		go d.remoteDesktop.StopAll("remote desktop was turned off on this computer")
	}
}

// handleRemoteDesktopSessionRPC serves the remote_desktop.* requests.
func (d *Daemon) handleRemoteDesktopSessionRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgRemoteDesktopStatusReq:
		d.sendSessionReply(client, protocol.MsgRemoteDesktopStatusResp, sm.RequestID, d.remoteDesktop.Status(false), nil)
	case protocol.MsgRemoteDesktopPermissionsReq:
		// Asks the OS on this machine for the missing grants; its prompts appear on the host's screen.
		d.sendSessionReply(client, protocol.MsgRemoteDesktopPermissionsResp, sm.RequestID, d.remoteDesktop.Status(true), nil)
	case protocol.MsgRemoteDesktopStartReq:
		var req protocol.RemoteDesktopStartRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgRemoteDesktopStartResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.remoteDesktop.Start(remotedesktop.Owner{ClientID: client.id, Name: client.remoteDesktopName(), Send: client.enqueueBinary}, req)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgRemoteDesktopStartResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgRemoteDesktopStartResp, sm.RequestID, resp, nil)
	case protocol.MsgRemoteDesktopStopReq:
		var req protocol.RemoteDesktopStopRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgRemoteDesktopStopResp, sm.RequestID, nil, err)
			return true
		}
		if req.All {
			d.remoteDesktop.StopAll("remote control was ended on this computer")
			d.sendSessionReply(client, protocol.MsgRemoteDesktopStopResp, sm.RequestID, map[string]bool{"stopped": true}, nil)
			return true
		}
		err := d.remoteDesktop.Stop(client.id, req.StreamID)
		d.sendSessionReply(client, protocol.MsgRemoteDesktopStopResp, sm.RequestID, map[string]bool{"stopped": err == nil}, err)
	default:
		return false
	}
	return true
}

// handleRemoteDesktopInput queues an input from the read loop, so inputs keep the order the client sent them.
func (d *Daemon) handleRemoteDesktopInput(client *wsClient, sm protocol.SessionMessage) {
	var in protocol.RemoteDesktopInput
	if json.Unmarshal(sm.Data, &in) != nil {
		return
	}
	// A stream that ended or a full queue drops the input; the client learns the stream ended from its end frame.
	_ = d.remoteDesktop.Input(client.id, in)
}

// handleRemoteDesktopFrame applies a client's ack.
func (d *Daemon) handleRemoteDesktopFrame(client *wsClient, raw []byte) {
	op, streamID, seq, _, err := protocol.DecodeRemoteDesktopControl(raw)
	if err != nil || op != protocol.RemoteDesktopOpAck {
		return
	}
	d.remoteDesktop.Ack(client.id, streamID, seq)
}

// enqueueBinary queues a binary frame and reports whether the socket still takes frames.
func (c *wsClient) enqueueBinary(data []byte) bool {
	c.enqueue(websocket.MessageBinary, data)
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.closed
}

// remoteDesktopName is how the host's banner names this client: its app's name, else its principal's.
func (c *wsClient) remoteDesktopName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.meta.clientInfo != nil {
		if n := strings.TrimSpace(c.meta.clientInfo.Name); n != "" {
			return n
		}
	}
	return c.principalName
}
