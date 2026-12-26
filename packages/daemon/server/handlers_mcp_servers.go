//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// mcpProbeTimeout leaves a server started through a package runner time to download itself.
const mcpProbeTimeout = 60 * time.Second

// handleMcpServersRPC serves mcp_server.list, set, delete and test. A request needs the permission of its scope, as for the scope's secrets; testing and saving let the daemon run a command, so both need the one to manage it.
func (d *Daemon) handleMcpServersRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgMcpServerListReq:
		var req protocol.McpServerListRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.authorizeMcpScope(client, req.Scope, req.ScopeID, false)
		}
		if err != nil {
			d.sendSessionReply(client, protocol.MsgMcpServerListResp, sm.RequestID, nil, err)
			return true
		}
		list, err := d.store.ListMcpServers(req.Scope, req.ScopeID)
		if !client.permissions().has(secretScopePermission(req.Scope, true)) {
			for i := range list {
				list[i].Config = withoutMcpValues(list[i].Config)
			}
		}
		d.sendSessionReply(client, protocol.MsgMcpServerListResp, sm.RequestID, protocol.McpServerListResponse{Servers: list}, err)
		return true

	case protocol.MsgMcpServerSetReq:
		var req protocol.McpServerSetRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.checkMcpServer(client, &req.Server)
		}
		if err != nil {
			d.sendSessionReply(client, protocol.MsgMcpServerSetResp, sm.RequestID, nil, err)
			return true
		}
		saved, err := d.store.SaveMcpServer(req.Server)
		if err == nil {
			d.logger().Info("mcp server saved", "scope", saved.Scope, "scopeId", saved.ScopeID, "name", saved.Name, "disabled", saved.Disabled)
		}
		d.sendSessionReply(client, protocol.MsgMcpServerSetResp, sm.RequestID, protocol.McpServerSetResponse{Server: saved}, err)
		return true

	case protocol.MsgMcpServerDeleteReq:
		var req protocol.McpServerDeleteRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.authorizeMcpScope(client, req.Scope, req.ScopeID, true)
		}
		if err != nil {
			d.sendSessionReply(client, protocol.MsgMcpServerDeleteResp, sm.RequestID, nil, err)
			return true
		}
		ok, err := d.store.DeleteMcpServer(req.Scope, req.ScopeID, req.Name)
		if ok {
			d.logger().Info("mcp server deleted", "scope", req.Scope, "scopeId", req.ScopeID, "name", req.Name)
		}
		d.sendSessionReply(client, protocol.MsgMcpServerDeleteResp, sm.RequestID, protocol.McpServerDeleteResponse{Deleted: ok}, err)
		return true

	case protocol.MsgMcpServerTestReq:
		var req protocol.McpServerTestRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.checkMcpServer(client, &req.Server)
		}
		if err != nil {
			d.sendSessionReply(client, protocol.MsgMcpServerTestResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgMcpServerTestResp, sm.RequestID, d.testMcpServer(ctx, req.Server), nil)
		return true
	}
	return false
}

// checkMcpServer authorizes a change of srv's scope and normalizes the server.
func (d *Daemon) checkMcpServer(client *wsClient, srv *protocol.SharedMcpServer) error {
	if err := d.authorizeMcpScope(client, srv.Scope, srv.ScopeID, true); err != nil {
		return err
	}
	if !protocol.ValidMcpServerName(srv.Name) {
		return errors.New(`the name of an MCP server has 1 to 64 letters, digits, "-" and "_"; "kaji" is taken`)
	}
	cfg, err := protocol.NormalizeMcpServer(srv.Config)
	srv.Config = cfg
	return err
}

func (d *Daemon) authorizeMcpScope(client *wsClient, scope protocol.SecretScope, scopeID string, manage bool) error {
	if scope != protocol.SecretScopeDaemon && scope != protocol.SecretScopeProject {
		return fmt.Errorf("MCP servers belong to the daemon or a project, not to scope %q", scope)
	}
	if scope == protocol.SecretScopeDaemon && scopeID != "" {
		return errors.New("a daemon-wide MCP server has no scope ID")
	}
	return d.authorizeSecretScope(client, scope, scopeID, manage)
}

// withoutMcpValues keeps what tells servers apart, the command, the host of the URL and the names of variables and headers, and leaves out wherever somebody may have written a credential.
func withoutMcpValues(c protocol.McpServerConfig) protocol.McpServerConfig {
	blank := func(m map[string]string) map[string]string {
		if m == nil {
			return nil
		}
		out := make(map[string]string, len(m))
		for k := range m {
			out[k] = ""
		}
		return out
	}
	c.Env, c.Headers, c.Args = blank(c.Env), blank(c.Headers), nil
	if u, err := url.Parse(c.URL); err == nil && c.URL != "" {
		c.URL = u.Scheme + "://" + u.Host
	} else {
		c.URL = ""
	}
	return c
}

// testMcpServer lists the tools of srv from the directory and with the secrets its sessions have.
func (d *Daemon) testMcpServer(ctx context.Context, srv protocol.SharedMcpServer) protocol.McpServerTestResponse {
	dir, _ := os.UserHomeDir()
	if srv.Scope == protocol.SecretScopeProject {
		if p, ok, err := d.store.GetProject(srv.ScopeID); err == nil && ok {
			dir = p.Path
		}
	}
	env, red := d.secrets.ScopeEnv(srv.Scope, srv.ScopeID)
	cfg, missing := protocol.ExpandMcpSecrets(srv.Config, env)
	if len(missing) > 0 {
		slices.Sort(missing)
		return protocol.McpServerTestResponse{Tools: []string{}, Error: "no secret is named " + strings.Join(slices.Compact(missing), ", ")}
	}
	ctx, cancel := context.WithTimeout(ctx, mcpProbeTimeout)
	defer cancel()
	tools, err := providers.ProbeMCPServer(ctx, dir, cfg)
	if err != nil {
		return protocol.McpServerTestResponse{Tools: []string{}, Error: red.Redact(err.Error())}
	}
	return protocol.McpServerTestResponse{Tools: tools}
}

// sharedMcpServers are the servers a workspace's sessions get besides their own: the daemon's, and its project's over those of the same name. A project turns off a server of the daemon by a disabled one of that name.
func (d *Daemon) sharedMcpServers(workspaceID string) map[string]protocol.McpServerConfig {
	var scopes [2]struct {
		scope   protocol.SecretScope
		scopeID string
	}
	scopes[0].scope = protocol.SecretScopeDaemon
	nScopes := 1
	if workspaceID != "" {
		if w, ok, err := d.store.GetWorkspace(workspaceID); err == nil && ok && w.ProjectID != "" {
			scopes[1].scope = protocol.SecretScopeProject
			scopes[1].scopeID = w.ProjectID
			nScopes = 2
		}
	}
	var env map[string]string
	var out map[string]protocol.McpServerConfig
	for i := 0; i < nScopes; i++ {
		s := scopes[i]
		list, err := d.store.ListMcpServers(s.scope, s.scopeID)
		if err != nil {
			d.logger().Warn("shared mcp servers unavailable", "scope", s.scope, "scopeId", s.scopeID, "err", err)
			continue
		}
		for _, srv := range list {
			if srv.Disabled {
				delete(out, srv.Name)
				continue
			}
			if env == nil {
				env = d.workspaceSecretEnv(workspaceID)
			}
			cfg, missing := protocol.ExpandMcpSecrets(srv.Config, env)
			if len(missing) > 0 {
				d.logger().Warn("mcp server names a secret that does not exist", "server", srv.Name, "secrets", missing)
			}
			if out == nil {
				out = make(map[string]protocol.McpServerConfig, len(list))
			}
			out[srv.Name] = cfg
		}
	}
	return out
}
