//go:build !js

package server

import (
	"encoding/json"
	"fmt"
	"maps"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleSecretsRPC serves secret.list, secret.set and secret.delete. The permission table admits a session holding the operation's workspace or daemon permission; each request is then held to its scope's own: daemon secrets need daemon.read or daemon.manage, project and workspace secrets workspace.read or workspace.manage. No reply carries a value.
func (d *Daemon) handleSecretsRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgSecretListReq:
		var req protocol.SecretListRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSecretListResp, sm.RequestID, nil, err)
			return true
		}
		if err := d.authorizeSecretScope(client, req.Scope, req.ScopeID, false); err != nil {
			d.sendSessionReply(client, protocol.MsgSecretListResp, sm.RequestID, nil, err)
			return true
		}
		list, err := d.secrets.List(req.Scope, req.ScopeID)
		d.sendSessionReply(client, protocol.MsgSecretListResp, sm.RequestID, protocol.SecretListResponse{Secrets: list}, err)
		return true

	case protocol.MsgSecretSetReq:
		var req protocol.SecretSetRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSecretSetResp, sm.RequestID, nil, err)
			return true
		}
		if err := d.authorizeSecretScope(client, req.Scope, req.ScopeID, true); err != nil {
			d.sendSessionReply(client, protocol.MsgSecretSetResp, sm.RequestID, nil, err)
			return true
		}
		info, err := d.secrets.Set(req)
		if err == nil {
			d.logger().Info("secret saved", "scope", info.Scope, "scopeId", info.ScopeID, "name", info.Name)
		}
		d.sendSessionReply(client, protocol.MsgSecretSetResp, sm.RequestID, protocol.SecretSetResponse{Secret: info}, err)
		return true

	case protocol.MsgSecretDeleteReq:
		var req protocol.SecretDeleteRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSecretDeleteResp, sm.RequestID, nil, err)
			return true
		}
		if err := d.authorizeSecretScope(client, req.Scope, req.ScopeID, true); err != nil {
			d.sendSessionReply(client, protocol.MsgSecretDeleteResp, sm.RequestID, nil, err)
			return true
		}
		ok, err := d.secrets.Delete(req.Scope, req.ScopeID, req.Name)
		if ok {
			d.logger().Info("secret deleted", "scope", req.Scope, "scopeId", req.ScopeID, "name", req.Name)
		}
		d.sendSessionReply(client, protocol.MsgSecretDeleteResp, sm.RequestID, protocol.SecretDeleteResponse{Deleted: ok}, err)
		return true
	}
	return false
}

// secretScopePermission is the permission a secret operation needs in its scope.
func secretScopePermission(scope protocol.SecretScope, manage bool) protocol.DaemonPermission {
	switch {
	case scope == protocol.SecretScopeDaemon && manage:
		return protocol.PermDaemonManage
	case scope == protocol.SecretScopeDaemon:
		return protocol.PermDaemonRead
	case manage:
		return protocol.PermWorkspaceManage
	}
	return protocol.PermWorkspaceRead
}

// authorizeSecretScope checks the session holds the scope's permission and the scope's project or workspace exists.
func (d *Daemon) authorizeSecretScope(client *wsClient, scope protocol.SecretScope, scopeID string, manage bool) error {
	if !scope.Valid() {
		return fmt.Errorf("unknown secret scope %q", scope)
	}
	if need := secretScopePermission(scope, manage); !client.permissions().has(need) {
		return fmt.Errorf("permission denied: %s secrets require %s", scope, need)
	}
	switch scope {
	case protocol.SecretScopeProject:
		if _, ok, err := d.store.GetProject(scopeID); err != nil || !ok {
			return fmt.Errorf("project %q not found", scopeID)
		}
	case protocol.SecretScopeWorkspace:
		if _, ok, err := d.store.GetWorkspace(scopeID); err != nil || !ok {
			return fmt.Errorf("workspace %q not found", scopeID)
		}
	}
	return nil
}

// effectiveSecretNames names the secrets in effect for a workspace for the env editor's locked rows, leaving out daemon secrets a session without daemon.read may not list.
func (d *Daemon) effectiveSecretNames(client *wsClient, workspaceID string) []protocol.SecretInfo {
	all, err := d.secrets.Effective(workspaceID)
	if err != nil {
		d.logger().Warn("list workspace secrets", "workspaceId", workspaceID, "err", err)
		return nil
	}
	if client.permissions().has(protocol.PermDaemonRead) {
		return all
	}
	out := all[:0]
	for _, s := range all {
		if s.Scope != protocol.SecretScopeDaemon {
			out = append(out, s)
		}
	}
	return out
}

// workspaceSecretEnv is the layered secret values for a workspace's processes; a secret that cannot be opened is logged by name and left out.
func (d *Daemon) workspaceSecretEnv(workspaceID string) map[string]string {
	env, err := d.secrets.Env(workspaceID)
	if err != nil {
		d.logger().Warn("workspace secrets unavailable", "workspaceId", workspaceID, "err", err)
	}
	return env
}

// withWorkspaceSecrets layers a workspace's secrets over a process environment (mergedWorkspaceSecrets beside mergedWorkspaceEnv): .env, workspace variables and terminal profiles cannot override a secret, and a conflict is logged by name.
func (d *Daemon) withWorkspaceSecrets(workspaceID string, env map[string]string) map[string]string {
	sec := d.workspaceSecretEnv(workspaceID)
	if len(sec) == 0 {
		return env
	}
	out := make(map[string]string, len(env)+len(sec))
	maps.Copy(out, env)
	for k, v := range sec {
		if old, ok := out[k]; ok && old != v {
			d.logger().Warn("environment variable overridden by secret", "workspaceId", workspaceID, "name", k)
		}
		out[k] = v
	}
	return out
}

// secretRedactor masks a workspace's secrets; nil when it has none.
func (d *Daemon) secretRedactor(workspaceID string) *secrets.Redactor {
	return d.secrets.Redactor(workspaceID)
}

// sessionSecrets gives sessions their workspace's secrets (session.SecretSource).
type sessionSecrets struct{ d *Daemon }

func (a sessionSecrets) SecretEnv(workspaceID string) map[string]string {
	return a.d.workspaceSecretEnv(workspaceID)
}

func (a sessionSecrets) SecretRedactor(workspaceID string) *secrets.Redactor {
	return a.d.secretRedactor(workspaceID)
}

// redactNotification masks a workspace's secrets in a notification's title and body, before it reaches a client or a push.
func (d *Daemon) redactNotification(workspaceID string, n protocol.AttentionNotification) protocol.AttentionNotification {
	r := d.secretRedactor(workspaceID)
	n.Title = r.Redact(n.Title)
	n.Body = r.Redact(n.Body)
	return n
}

// terminalWorkspaceID is the workspace a terminal belongs to, empty when it has none or is gone.
func (d *Daemon) terminalWorkspaceID(terminalID string) string {
	if info, ok := d.terminals.Get(terminalID); ok {
		return info.WorkspaceID
	}
	return ""
}

// redactTerminalCapture masks a terminal's workspace secrets in captured output, for Kaji MCP's capture_terminal and terminal.capture.
func (d *Daemon) redactTerminalCapture(terminalID string, res protocol.TerminalCaptureResult) protocol.TerminalCaptureResult {
	r := d.secretRedactor(d.terminalWorkspaceID(terminalID))
	if r == nil {
		return res
	}
	res.Output = r.Redact(res.Output)
	lines := make([]string, len(res.Lines))
	for i, l := range res.Lines {
		lines[i] = r.Redact(l)
	}
	res.Lines = lines
	return res
}

// redactSetupSnapshot masks a workspace's secrets, which its setup commands run with, in their logs and error before the snapshot is kept or broadcast.
func (d *Daemon) redactSetupSnapshot(workspaceID string, snap protocol.WorkspaceSetupSnapshot) protocol.WorkspaceSetupSnapshot {
	r := d.secretRedactor(workspaceID)
	if r == nil {
		return snap
	}
	snap.Error = r.Redact(snap.Error)
	snap.Detail.Log = r.Redact(snap.Detail.Log)
	cmds := make([]protocol.WorktreeSetupCommand, len(snap.Detail.Commands))
	for i, c := range snap.Detail.Commands {
		c.Log = r.Redact(c.Log)
		cmds[i] = c
	}
	snap.Detail.Commands = cmds
	return snap
}
