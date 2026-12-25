package client

import (
	"context"
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Plugin runtime ---

// PluginLogs returns a plugin's recent output tail (all retained lines when limit <= 0).
func (c *Client) PluginLogs(ctx context.Context, pluginID string, limit int) ([]protocol.PluginLogEntry, error) {
	var out []protocol.PluginLogEntry
	err := c.Call(ctx, protocol.MsgPluginLogsReq, protocol.PluginLogsRequest{PluginID: pluginID, Limit: limit}, &out)
	return out, err
}

// ReloadPlugin stops a plugin, re-reads it from disk and starts it again.
func (c *Client) ReloadPlugin(ctx context.Context, pluginID string) (protocol.PluginManifest, error) {
	var out protocol.PluginManifest
	err := c.Call(ctx, protocol.MsgPluginReloadReq, map[string]string{"pluginId": pluginID}, &out)
	return out, err
}

// InstallPluginSource installs a plugin from a directory, git:owner/repo[:subdir], a Git URL, or npm:package[@version].
func (c *Client) InstallPluginSource(ctx context.Context, req protocol.PluginSourceInstallRequest) (protocol.PluginManifest, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
	}
	var out protocol.PluginManifest
	err := c.Call(ctx, protocol.MsgPluginSourceInstallReq, req, &out)
	return out, err
}

// PreviewPluginUpdates checks managed plugins for updates without changing them.
func (c *Client) PreviewPluginUpdates(ctx context.Context, req protocol.PluginUpdatePreviewRequest) ([]protocol.PluginUpdatePreview, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
	}
	var out []protocol.PluginUpdatePreview
	err := c.Call(ctx, protocol.MsgPluginUpdatePreviewReq, req, &out)
	return out, err
}

// ApplyPluginUpdates applies reviewed update proposals.
func (c *Client) ApplyPluginUpdates(ctx context.Context, proposals []protocol.PluginUpdateProposal) ([]protocol.PluginUpdateResult, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
	}
	var out []protocol.PluginUpdateResult
	err := c.Call(ctx, protocol.MsgPluginUpdateApplyReq, protocol.PluginUpdateApplyRequest{Proposals: proposals}, &out)
	return out, err
}

// SubscribePluginRPC opens a plugin RPC subscription; events arrive through EventHandlers.OnPluginRPCEvent.
func (c *Client) SubscribePluginRPC(ctx context.Context, pluginID, method string, input any) (string, error) {
	var raw json.RawMessage
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return "", err
		}
		raw = b
	}
	var out protocol.PluginRPCSubscribeResponse
	err := c.Call(ctx, protocol.MsgPluginRPCSubscribeReq, protocol.PluginRPCSubscribeRequest{PluginID: pluginID, Method: method, Input: raw}, &out)
	return out.SubscriptionID, err
}

// UnsubscribePluginRPC ends a plugin RPC subscription.
func (c *Client) UnsubscribePluginRPC(ctx context.Context, subscriptionID string) error {
	return c.Call(ctx, protocol.MsgPluginRPCUnsubscribeReq, map[string]string{"subscriptionId": subscriptionID}, nil)
}

// SetPluginsEnabled flips the daemon's global pluginsEnabled switch.
func (c *Client) SetPluginsEnabled(ctx context.Context, enabled bool) error {
	return c.Call(ctx, protocol.MsgPluginGlobalSetReq, protocol.PluginGlobalSetRequest{Enabled: enabled}, nil)
}

// AppendPluginTimeline appends a plugin card to a session timeline.
func (c *Client) AppendPluginTimeline(ctx context.Context, req protocol.SessionTimelineAppendRequest) (protocol.TimelineRow, error) {
	var out protocol.TimelineRow
	err := c.Call(ctx, protocol.MsgSessionTimelineAppendReq, req, &out)
	return out, err
}

func (c *Client) dispatchPluginEvent(sm protocol.SessionMessage) {
	switch sm.Type {
	case protocol.MsgPluginNotificationEvent:
		if c.handlers.OnPluginNotification != nil {
			var n protocol.PluginNotification
			if json.Unmarshal(sm.Data, &n) == nil {
				c.handlers.OnPluginNotification(n)
			}
		}
	case protocol.MsgPluginRPCEvent:
		if c.handlers.OnPluginRPCEvent != nil {
			var ev protocol.PluginRPCEventPayload
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnPluginRPCEvent(ev)
			}
		}
	case protocol.MsgPluginListChangedEvent:
		if c.handlers.OnPluginsChanged != nil {
			var list []protocol.PluginManifest
			if json.Unmarshal(sm.Data, &list) == nil {
				c.handlers.OnPluginsChanged(list)
			}
		}
	case protocol.MsgPluginRPCClosedEvent:
		if c.handlers.OnPluginRPCClosed != nil {
			var ev protocol.PluginRPCClosedPayload
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnPluginRPCClosed(ev)
			}
		}
	}
}
