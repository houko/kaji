package client

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Connected clients ---

// ListConnectedClients returns the daemon's live sessions; observe subscribes this session to daemon.clients.changed events (delivered through EventHandlers.OnEvent).
func (c *Client) ListConnectedClients(ctx context.Context, includeInternal, observe bool) (protocol.ConnectedClientsSnapshot, error) {
	var out protocol.ConnectedClientsSnapshot
	err := c.Call(ctx, protocol.MsgDaemonClientsListReq, protocol.ConnectedClientsRequest{IncludeInternal: includeInternal, Observe: observe}, &out)
	return out, err
}

// DisconnectClient closes the sockets of another session.
func (c *Client) DisconnectClient(ctx context.Context, req protocol.DisconnectClientRequest) error {
	return c.Call(ctx, protocol.MsgDaemonClientKickReq, req, nil)
}

// --- Connected hosts ---

// UpdateHubHost changes a saved host (name, connection, enabled state, identity replacement).
func (c *Client) UpdateHubHost(ctx context.Context, req protocol.UpdateConnectedHostRequest) (protocol.ConnectedHost, error) {
	var out protocol.ConnectedHost
	err := c.Call(ctx, protocol.MsgHubUpdateHostReq, req, &out)
	return out, err
}

// RouteCall forwards one session RPC to a connected host through this daemon's host link and decodes the response into out.
func (c *Client) RouteCall(ctx context.Context, hostID, msgType string, req, out any) error {
	var raw json.RawMessage
	if err := c.Call(ctx, protocol.MsgHubRouteCallReq, protocol.HostRouteCallRequest{HostID: hostID, Type: msgType, Data: req}, &raw); err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// --- Tunnel exposures ---

func (c *Client) ListTunnelProviders(ctx context.Context) ([]protocol.TunnelProviderInfo, error) {
	var out []protocol.TunnelProviderInfo
	err := c.Call(ctx, protocol.MsgTunnelProvidersReq, nil, &out)
	return out, err
}

func (c *Client) ListTunnelExposures(ctx context.Context) ([]protocol.TunnelExposure, error) {
	var out []protocol.TunnelExposure
	err := c.Call(ctx, protocol.MsgTunnelExposuresReq, nil, &out)
	return out, err
}

func (c *Client) OpenTunnelExposure(ctx context.Context, req protocol.TunnelExposureOpenRequest) (protocol.TunnelExposure, error) {
	var out protocol.TunnelExposure
	err := c.Call(ctx, protocol.MsgTunnelExposureOpenReq, req, &out)
	return out, err
}

func (c *Client) CloseTunnelExposure(ctx context.Context, id string) (bool, error) {
	var out struct {
		Closed bool `json:"closed"`
	}
	err := c.Call(ctx, protocol.MsgTunnelExposureCloseReq, map[string]string{"id": id}, &out)
	return out.Closed, err
}

func (c *Client) OpenScriptTunnel(ctx context.Context, req protocol.ScriptTunnelRequest) (protocol.TunnelExposure, error) {
	var out protocol.TunnelExposure
	err := c.Call(ctx, protocol.MsgScriptTunnelOpenReq, req, &out)
	return out, err
}

func (c *Client) CloseScriptTunnel(ctx context.Context, req protocol.ScriptTunnelRequest) (bool, error) {
	var out struct {
		Closed bool `json:"closed"`
	}
	err := c.Call(ctx, protocol.MsgScriptTunnelCloseReq, req, &out)
	return out.Closed, err
}
