//go:build !js

package server

import (
	"encoding/json"
	"strings"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/daemon/devices"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startRemoteDesktop creates the remote desktop service over the OS backend; d.opts.RemoteDesktopBackend replaces it in tests.
func (d *Daemon) startRemoteDesktop(workerBin string) {
	backend, attached := d.opts.RemoteDesktopBackend, d.opts.RemoteDesktopDevices
	d.simulators = d.opts.RemoteSimulators
	if backend == nil {
		backend = remotedesktop.NewBackend()
		if attached == nil {
			all := devices.New(workerBin)
			attached = all
			if d.simulators == nil {
				d.simulators = all.Simulators
			}
		}
	}
	d.remoteDesktop = remotedesktop.New(remotedesktop.Options{
		Backend:         backend,
		Devices:         attached,
		Enabled:         func() bool { return d.cfgMgr.Config().RemoteDesktop },
		SessionsEnabled: func() bool { return d.cfgMgr.Config().SessionComputerUse },
		SessionsChanged: func(sessions []protocol.RemoteDesktopSession) {
			// The desktop may take a moment to answer, which the stream does not wait for.
			go d.screenWatchedChanged()
			d.broadcastSessionEvent(protocol.MsgRemoteDesktopSessionsEvent, protocol.RemoteDesktopStatus{Enabled: d.cfgMgr.Config().RemoteDesktop, Sessions: sessions})
		},
	})
	d.startRemoteVideo(workerBin)
}

// screenWatchedChanged keeps the display on while a client watches it or a session operates it: looking is no input, so the computer would turn it off and lock itself under their eyes. The release delay of the holder covers a client that reconnects.
func (d *Daemon) screenWatchedChanged() {
	// Changes can arrive out of order, so each one looks at what is so now.
	d.screenOnMu.Lock()
	defer d.screenOnMu.Unlock()
	d.screenOn.Set("remote-desktop", d.remoteDesktop.ScreenWatched())
}

// remoteDesktopConfigChanged ends every stream once the host turns remote desktop off, and every session's control once it turns computer use off, which also lets back in the sessions its user stopped.
func (d *Daemon) remoteDesktopConfigChanged(cfg protocol.DaemonConfig) {
	if !cfg.RemoteDesktop {
		go d.remoteDesktop.StopStreams("remote desktop was turned off on this computer")
	}
	if !cfg.SessionComputerUse {
		d.remoteDesktop.SessionsTurnedOff()
	}
}

// daemonComputerTools serves the computer_* MCP tools from the remote desktop service, which starts after the MCP server is built.
type daemonComputerTools struct{ d *Daemon }

func (c daemonComputerTools) Displays(a remotedesktop.Controller) ([]protocol.RemoteDisplay, error) {
	return c.d.remoteDesktop.SessionDisplays(a)
}

func (c daemonComputerTools) Screenshot(a remotedesktop.Controller, displayID int) (remotedesktop.SessionShot, error) {
	return c.d.remoteDesktop.SessionScreenshot(a, displayID)
}

func (c daemonComputerTools) Input(a remotedesktop.Controller, displayID int, in protocol.RemoteDesktopInput) error {
	return c.d.remoteDesktop.SessionInput(a, displayID, in)
}

func (c daemonComputerTools) CanReadControls() bool {
	return c.d.remoteDesktop != nil && c.d.remoteDesktop.CanReadControls()
}

func (c daemonComputerTools) Controls(a remotedesktop.Controller, app, search string, menus bool) (remotedesktop.ControlList, error) {
	return c.d.remoteDesktop.SessionControls(a, app, search, menus)
}

func (c daemonComputerTools) ControlDo(a remotedesktop.Controller, number int, action string) error {
	return c.d.remoteDesktop.SessionControlDo(a, number, action)
}

func (c daemonComputerTools) ControlText(a remotedesktop.Controller, number int, text string) error {
	return c.d.remoteDesktop.SessionControlText(a, number, text)
}

// handleRemoteDesktopSessionRPC serves the remote_desktop.* requests.
func (d *Daemon) handleRemoteDesktopSessionRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgRemoteDesktopStatusReq:
		d.sendSessionReply(client, protocol.MsgRemoteDesktopStatusResp, sm.RequestID, d.remoteDesktop.Status(), nil)
	case protocol.MsgRemoteDesktopPermissionsReq:
		// Older clients send no payload and mean every missing grant.
		var req protocol.RemoteDesktopPermissionsRequest
		if len(sm.Data) > 0 {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				d.sendSessionReply(client, protocol.MsgRemoteDesktopPermissionsResp, sm.RequestID, nil, err)
				return true
			}
		}
		if err := d.remoteDesktop.RequestGrant(req.Grant); err != nil {
			d.sendSessionReply(client, protocol.MsgRemoteDesktopPermissionsResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgRemoteDesktopPermissionsResp, sm.RequestID, d.remoteDesktop.Status(), nil)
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
	case protocol.MsgRemoteDesktopVideoReq:
		ticket, err := d.issueRemoteVideoTicket(client, sm.Data)
		d.sendSessionReply(client, protocol.MsgRemoteDesktopVideoResp, sm.RequestID, ticket, err)
	case protocol.MsgRemoteDesktopStopReq:
		var req protocol.RemoteDesktopStopRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgRemoteDesktopStopResp, sm.RequestID, nil, err)
			return true
		}
		if req.All {
			d.remoteDesktop.StopAll("remote control was ended on this computer")
			d.sendSessionReply(client, protocol.MsgRemoteDesktopStopResp, sm.RequestID, rawJSONStoppedTrue, nil)
			return true
		}
		err := d.remoteDesktop.Stop(client.id, req.StreamID)
		d.sendSessionReply(client, protocol.MsgRemoteDesktopStopResp, sm.RequestID, rawJSONStoppedTrue, err)
	default:
		return false
	}
	return true
}

//go:noinline
func unmarshalRemoteDesktopInputFallback(b []byte) (protocol.RemoteDesktopInput, error) {
	var in protocol.RemoteDesktopInput
	err := json.Unmarshal(b, &in)
	return in, err
}

// handleRemoteDesktopInput queues an input from the read loop, so inputs keep the order the client sent them.
func (d *Daemon) handleRemoteDesktopInput(client *wsClient, sm protocol.SessionMessage) {
	var in protocol.RemoteDesktopInput
	if !decodeRemoteDesktopInputFast(sm.Data, &in) {
		var err error
		if in, err = unmarshalRemoteDesktopInputFallback(sm.Data); err != nil {
			return
		}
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
