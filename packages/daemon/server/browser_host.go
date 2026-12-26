package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/daemon/browsertools"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// daemonBrowserTools adapts the broker and the daemon's browser tools setting to the MCP tools.
type daemonBrowserTools struct{ d *Daemon }

func (t daemonBrowserTools) Enabled() bool { return t.d.cfgMgr.Config().BrowserTools }

func (t daemonBrowserTools) ListHosts() []protocol.BrowserHostTarget {
	return t.d.browserTools.ListHosts()
}

func (t daemonBrowserTools) Execute(ctx context.Context, in browsertools.ExecuteInput) protocol.BrowserAutomationResponse {
	return t.d.browserTools.Execute(ctx, in)
}

// handleBrowserHostRPC serves browser host registration and automation responses from UI clients.
func (d *Daemon) handleBrowserHostRPC(_ context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgBrowserHostRegisterReq:
		var reg protocol.BrowserHostRegistration
		if err := json.Unmarshal(sm.Data, &reg); err != nil {
			d.sendSessionReply(client, protocol.MsgBrowserHostRegisterResp, sm.RequestID, nil, err)
			return true
		}
		if strings.TrimSpace(reg.HostKind) == "" || len(reg.SupportedCommands) == 0 {
			d.sendSessionReply(client, protocol.MsgBrowserHostRegisterResp, sm.RequestID, nil, errors.New("browser host registration needs hostKind and supportedCommands"))
			return true
		}
		if r := []rune(reg.Label); len(r) > 160 {
			reg.Label = string(r[:160])
		}
		target, unregister := d.browserTools.Register(browsertools.HostClient{
			ConnectionID:      client.id,
			HostKind:          reg.HostKind,
			Label:             reg.Label,
			InstanceID:        reg.InstanceID,
			SupportedCommands: reg.SupportedCommands,
			Send: func(req protocol.BrowserAutomationRequest) error {
				return d.sendSessionEvent(client, protocol.MsgBrowserAutomationExecuteEvent, req)
			},
		})
		if !client.onClose("browser-host:"+target.BrowserHostID, unregister) {
			return true
		}
		d.sendSessionReply(client, protocol.MsgBrowserHostRegisterResp, sm.RequestID, protocol.BrowserHostRegisterResponse{BrowserHostID: target.BrowserHostID}, nil)
		return true

	case protocol.MsgBrowserAutomationResultReq:
		var resp protocol.BrowserAutomationResponse
		if err := json.Unmarshal(sm.Data, &resp); err != nil {
			d.sendSessionReply(client, protocol.MsgBrowserAutomationResultResp, sm.RequestID, nil, err)
			return true
		}
		accepted := d.browserTools.Receive(resp, client.id)
		d.sendSessionReply(client, protocol.MsgBrowserAutomationResultResp, sm.RequestID, map[string]bool{"accepted": accepted}, nil)
		return true
	}
	return false
}

// sendSessionEvent pushes one session event to a single client.
func (d *Daemon) sendSessionEvent(client *wsClient, eventType string, data any) error {
	raw, err := protocol.MarshalSessionPayload(data)
	if err != nil {
		return err
	}
	smBytes, err := json.Marshal(protocol.SessionMessage{Type: eventType, Data: raw})
	if err != nil {
		return err
	}
	envBytes, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
	if err != nil {
		return err
	}
	client.mu.Lock()
	closed := client.closed
	client.mu.Unlock()
	if closed {
		return errors.New("browser host connection is closed")
	}
	client.enqueue(websocket.MessageText, envBytes)
	return nil
}

// ExecuteBrowserTool runs one browser_* command through the broker as a session tool call would, regardless of the browserTools setting.
func (d *Daemon) ExecuteBrowserTool(ctx context.Context, in browsertools.ExecuteInput) protocol.BrowserAutomationResponse {
	return d.browserTools.Execute(ctx, in)
}
