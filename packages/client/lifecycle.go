package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RestartServer asks the daemon to restart its process. The connection drops once the daemon acts on it; reconnect and compare DaemonStatus "startedAt" to confirm the replacement.
func (c *Client) RestartServer(ctx context.Context, req protocol.RestartServerRequest) (protocol.LifecycleAck, error) {
	var out protocol.LifecycleAck
	return out, c.Call(ctx, protocol.MsgRestartServerReq, req, &out)
}

// ShutdownServer asks the daemon to exit, closing its terminals unless keepTerminals is set.
func (c *Client) ShutdownServer(ctx context.Context, keepTerminals bool) (protocol.LifecycleAck, error) {
	var out protocol.LifecycleAck
	return out, c.Call(ctx, protocol.MsgShutdownServerReq, protocol.ShutdownServerRequest{KeepTerminals: keepTerminals}, &out)
}

// Diagnostics returns the daemon's redacted plain-text diagnostic report.
func (c *Client) Diagnostics(ctx context.Context) (string, error) {
	var out protocol.DiagnosticsResponse
	err := c.Call(ctx, protocol.MsgDiagnosticsReq, nil, &out)
	return out.Diagnostic, err
}

// DaemonLogs returns up to lines trailing lines of the daemon log.
func (c *Client) DaemonLogs(ctx context.Context, lines int) (protocol.DaemonLogsResponse, error) {
	var out protocol.DaemonLogsResponse
	return out, c.Call(ctx, protocol.MsgDaemonLogsReq, protocol.DaemonLogsRequest{Lines: lines}, &out)
}

// ReloadDaemonConfig rereads config.yaml on the daemon and applies it, returning the loaded config.
func (c *Client) ReloadDaemonConfig(ctx context.Context) (protocol.DaemonConfig, error) {
	var out protocol.DaemonConfig
	return out, c.Call(ctx, protocol.MsgDaemonReloadReq, nil, &out)
}

// TestProxy lets the daemon ask a host through its proxy. It may take 15 seconds.
func (c *Client) TestProxy(ctx context.Context) (protocol.ProxyTestResponse, error) {
	var out protocol.ProxyTestResponse
	return out, c.Call(ctx, protocol.MsgProxyTestReq, nil, &out)
}
