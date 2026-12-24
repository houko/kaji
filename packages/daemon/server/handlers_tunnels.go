//go:build !js

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const serviceTunnelPrefix = "service:"

// serviceTunnelID names the exposure of a workspace script, so stop and exit can find and close it without the client (Paseo tunnels/service-tunnels.ts).
func serviceTunnelID(workspaceID, scriptID string) string {
	return serviceTunnelPrefix + workspaceID + ":" + scriptID
}

var slugUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

func tunnelSlugLabel(v string) string {
	s := strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(v), "-"), "-")
	if s == "" {
		return "untitled"
	}
	return s
}

// serviceTunnelSlug builds "<script>[--<branch>]--<project>", capped at 63 characters with an FNV-1a suffix when longer.
func serviceTunnelSlug(scriptName, branch, projectName string) string {
	parts := []string{tunnelSlugLabel(scriptName)}
	if b := strings.TrimSpace(branch); b != "" && b != "main" && b != "master" {
		parts = append(parts, tunnelSlugLabel(b))
	}
	parts = append(parts, tunnelSlugLabel(projectName))
	combined := strings.Join(parts, "--")
	const maxLen = 63
	if len(combined) <= maxLen {
		return combined
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(combined))
	suffix := fmt.Sprintf("%08x", h.Sum32())
	prefix := strings.TrimRight(combined[:maxLen-len(suffix)-2], "-")
	if prefix == "" {
		prefix = "svc"
	}
	return prefix + "--" + suffix
}

func (d *Daemon) openScriptTunnel(req protocol.ScriptTunnelRequest) (protocol.TunnelExposure, error) {
	ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
	if err != nil {
		return protocol.TunnelExposure{}, err
	}
	if !ok {
		return protocol.TunnelExposure{}, fmt.Errorf("workspace %q not found", req.WorkspaceID)
	}
	var script *protocol.ScriptStatus
	list, listErr := d.scripts.ListStatuses(ws.ID, ws.Cwd)
	for _, st := range list {
		if st.ScriptID == req.ScriptID {
			cp := st
			script = &cp
			break
		}
	}
	if script == nil && listErr != nil {
		return protocol.TunnelExposure{}, listErr
	}
	if script == nil {
		return protocol.TunnelExposure{}, fmt.Errorf("script %q not found", req.ScriptID)
	}
	if !script.Running || script.Port == 0 {
		return protocol.TunnelExposure{}, fmt.Errorf("script %q is not running on a port", script.Name)
	}
	provider := req.ProviderID
	if provider == "" {
		provider = "cloudflared"
	}
	projectName := ws.Title
	if ws.ProjectID != "" {
		if p, ok, err := d.store.GetProject(ws.ProjectID); err == nil && ok && p.Name != "" {
			projectName = p.Name
		}
	}
	return d.tunnels.Expose(protocol.TunnelExposureOpenRequest{
		ID:         serviceTunnelID(ws.ID, script.ScriptID),
		ProviderID: provider,
		Host:       "127.0.0.1",
		Port:       script.Port,
		Label:      script.Name,
		Slug:       serviceTunnelSlug(script.Name, ws.Branch, projectName),
	})
}

// onScriptStatusForTunnels closes a script's tunnel once the script stops.
func (d *Daemon) onScriptStatusForTunnels(st protocol.ScriptStatus) {
	if st.Running || d.tunnels == nil {
		return
	}
	d.tunnels.Close(serviceTunnelID(st.WorkspaceID, st.ScriptID))
}

func (d *Daemon) handleTunnelExposureRPC(_ context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgTunnelProvidersReq:
		d.sendSessionReply(client, protocol.MsgTunnelProvidersResp, sm.RequestID, d.tunnels.Providers(), nil)
		return true

	case protocol.MsgTunnelExposuresReq:
		d.sendSessionReply(client, protocol.MsgTunnelExposuresResp, sm.RequestID, d.tunnels.List(), nil)
		return true

	case protocol.MsgTunnelExposureOpenReq:
		var req protocol.TunnelExposureOpenRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgTunnelExposureOpenResp, sm.RequestID, nil, err)
			return true
		}
		if strings.HasPrefix(req.ID, serviceTunnelPrefix) {
			d.sendSessionReply(client, protocol.MsgTunnelExposureOpenResp, sm.RequestID, nil, fmt.Errorf("exposure ids starting with %q are reserved for workspace scripts", serviceTunnelPrefix))
			return true
		}
		e, err := d.tunnels.Expose(req)
		d.sendSessionReply(client, protocol.MsgTunnelExposureOpenResp, sm.RequestID, e, err)
		return true

	case protocol.MsgTunnelExposureCloseReq:
		var req struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		d.sendSessionReply(client, protocol.MsgTunnelExposureCloseResp, sm.RequestID, map[string]bool{"closed": d.tunnels.Close(req.ID)}, nil)
		return true

	case protocol.MsgScriptTunnelOpenReq:
		var req protocol.ScriptTunnelRequest
		_ = json.Unmarshal(sm.Data, &req)
		e, err := d.openScriptTunnel(req)
		d.sendSessionReply(client, protocol.MsgScriptTunnelOpenResp, sm.RequestID, e, err)
		return true

	case protocol.MsgScriptTunnelCloseReq:
		var req protocol.ScriptTunnelRequest
		_ = json.Unmarshal(sm.Data, &req)
		closed := d.tunnels.Close(serviceTunnelID(req.WorkspaceID, req.ScriptID))
		d.sendSessionReply(client, protocol.MsgScriptTunnelCloseResp, sm.RequestID, map[string]bool{"closed": closed}, nil)
		return true
	}
	return false
}
