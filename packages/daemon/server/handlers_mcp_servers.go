//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/oauth2"
)

// mcpProbeTimeout leaves a server started through a package runner time to download itself.
const mcpProbeTimeout = 60 * time.Second

// handleMcpServersRPC serves mcp_server.list, set, delete and test, the sign-in to a server, and the search of the directory of servers. A request needs the permission of its scope, as for the scope's secrets; testing and saving let the daemon run a command, so both need the one to manage it.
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
		for i := range list {
			list[i].SignedIn = d.signedInToMcp(list[i])
		}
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
			saved.SignedIn = d.signedInToMcp(saved)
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
			err = d.endMcpSignIn(ctx, protocol.SharedMcpServer{Name: req.Name, Scope: req.Scope, ScopeID: req.ScopeID})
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

	case protocol.MsgMcpSignInStartReq:
		var req protocol.McpSignInStartRequest
		var res protocol.McpSignInStartResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.authorizeMcpScope(client, req.Scope, req.ScopeID, true)
		}
		if err == nil {
			var srv protocol.SharedMcpServer
			if srv, err = d.savedMcpServer(req.Scope, req.ScopeID, req.Name); err == nil {
				res, err = d.startMcpSignIn(ctx, srv, req.RedirectURL)
			}
		}
		d.sendSessionReply(client, protocol.MsgMcpSignInStartResp, sm.RequestID, res, err)
		return true

	case protocol.MsgMcpSignInFinishReq:
		var req protocol.McpSignInFinishRequest
		var res protocol.McpServerTestResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			if flow := d.takeMcpSignIn(req.ID); flow == nil {
				err = errors.New("this sign-in is over: start it again")
			} else if err = d.authorizeMcpScope(client, flow.srv.Scope, flow.srv.ScopeID, true); err == nil {
				res, err = d.finishMcpSignIn(ctx, flow, req)
			}
		}
		d.sendSessionReply(client, protocol.MsgMcpSignInFinishResp, sm.RequestID, res, err)
		return true

	case protocol.MsgMcpSignOutReq:
		var req protocol.McpSignOutRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.authorizeMcpScope(client, req.Scope, req.ScopeID, true)
		}
		if err == nil {
			err = d.endMcpSignIn(ctx, protocol.SharedMcpServer{Name: req.Name, Scope: req.Scope, ScopeID: req.ScopeID})
		}
		d.sendSessionReply(client, protocol.MsgMcpSignOutResp, sm.RequestID, struct{}{}, err)
		return true

	case protocol.MsgMcpDirectorySearchReq:
		var req protocol.McpDirectorySearchRequest
		var res protocol.McpDirectorySearchResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			res, err = d.opts.McpDirectory.Search(ctx, req.Query, req.Cursor)
		}
		d.sendSessionReply(client, protocol.MsgMcpDirectorySearchResp, sm.RequestID, res, err)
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

func (d *Daemon) savedMcpServer(scope protocol.SecretScope, scopeID, name string) (protocol.SharedMcpServer, error) {
	list, err := d.store.ListMcpServers(scope, scopeID)
	if err != nil {
		return protocol.SharedMcpServer{}, err
	}
	i := slices.IndexFunc(list, func(s protocol.SharedMcpServer) bool { return s.Name == name })
	if i < 0 {
		return protocol.SharedMcpServer{}, fmt.Errorf("no %s MCP server is named %s", scope, name)
	}
	return list[i], nil
}

// signedInToMcp reports whether somebody signed in to srv at its present address.
func (d *Daemon) signedInToMcp(srv protocol.SharedMcpServer) bool {
	_, cfg, _, err := d.mcpServerAsSessionsGetIt(srv)
	if err != nil {
		return false
	}
	g, err := d.mcpGrantOf(srv, cfg.URL)
	return err == nil && g != nil
}

// mcpServerAsSessionsGetIt is srv with its secrets filled in, the directory its sessions work in, and what hides those secrets from a message.
func (d *Daemon) mcpServerAsSessionsGetIt(srv protocol.SharedMcpServer) (dir string, cfg protocol.McpServerConfig, redact func(string) string, err error) {
	dir, _ = os.UserHomeDir()
	if srv.Scope == protocol.SecretScopeProject {
		if p, ok, err := d.store.GetProject(srv.ScopeID); err == nil && ok {
			dir = p.Path
		}
	}
	env, red := d.secrets.ScopeEnv(srv.Scope, srv.ScopeID)
	cfg, missing := protocol.ExpandMcpSecrets(srv.Config, env)
	if len(missing) > 0 {
		slices.Sort(missing)
		return dir, cfg, red.Redact, errors.New("no secret is named " + strings.Join(slices.Compact(missing), ", "))
	}
	return dir, cfg, red.Redact, nil
}

// testMcpServer lists the tools of srv from the directory and with the secrets and the sign-in its sessions have.
func (d *Daemon) testMcpServer(ctx context.Context, srv protocol.SharedMcpServer) protocol.McpServerTestResponse {
	dir, cfg, redact, err := d.mcpServerAsSessionsGetIt(srv)
	if err != nil {
		return protocol.McpServerTestResponse{Tools: []string{}, Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, mcpProbeTimeout)
	defer cancel()
	handler := &mcpTestAuth{}
	for name := range cfg.Headers {
		handler.own = handler.own || strings.EqualFold(name, "Authorization")
	}
	if handler.token, err = d.mcpToken(ctx, srv, cfg.URL); err != nil {
		return protocol.McpServerTestResponse{Tools: []string{}, Error: redact(err.Error()), NeedsSignIn: errors.Is(err, errMcpSignInOver)}
	}
	tools, err := providers.ProbeMCPServer(ctx, dir, cfg, handler)
	if err != nil {
		return protocol.McpServerTestResponse{Tools: []string{}, Error: redact(err.Error()), NeedsSignIn: handler.asked}
	}
	for i := range tools {
		tools[i].Description = redact(tools[i].Description)
	}
	return protocol.McpServerTestResponse{}.WithTools(tools)
}

// mcpTestAuth signs a test in with what is there and notices when the server asks for a sign-in.
type mcpTestAuth struct {
	token *oauth2.Token
	// own means the server's headers hold a credential, so a refusal is about that one.
	own   bool
	asked bool
}

func (a *mcpTestAuth) TokenSource(context.Context) (oauth2.TokenSource, error) {
	if a.token == nil {
		return nil, nil
	}
	return oauth2.StaticTokenSource(a.token), nil
}

func (a *mcpTestAuth) Authorize(_ context.Context, _ *http.Request, resp *http.Response) error {
	_ = resp.Body.Close()
	if a.own || resp.StatusCode != http.StatusUnauthorized {
		// The transport asks once more and reports the refusal itself.
		return nil
	}
	a.asked = true
	return errors.New("the server asks for a sign-in")
}

// mcpServersInUse are the servers that are on for a workspace, by name: the daemon's, and its project's over those of the same name. A project turns off a server of the daemon by a disabled one of that name. After an error the list may be incomplete, or hold servers the project turned off.
func (d *Daemon) mcpServersInUse(workspaceID string) (map[string]protocol.SharedMcpServer, error) {
	out := map[string]protocol.SharedMcpServer{}
	add := func(scope protocol.SecretScope, scopeID string) error {
		list, err := d.store.ListMcpServers(scope, scopeID)
		if err != nil {
			return fmt.Errorf("list the MCP servers of the %s: %w", scope, err)
		}
		for _, srv := range list {
			if srv.Disabled {
				delete(out, srv.Name)
			} else {
				out[srv.Name] = srv
			}
		}
		return nil
	}
	err := add(protocol.SecretScopeDaemon, "")
	if workspaceID == "" {
		return out, err
	}
	w, ok, wsErr := d.store.GetWorkspace(workspaceID)
	if wsErr == nil && ok && w.ProjectID != "" {
		wsErr = add(protocol.SecretScopeProject, w.ProjectID)
	}
	return out, errors.Join(err, wsErr)
}

// sharedMcpServerOf is the server of that scope and name if sessions of a workspace get it, with its secrets filled in.
func (d *Daemon) sharedMcpServerOf(workspaceID string, scope protocol.SecretScope, name string) (srv protocol.SharedMcpServer, cfg protocol.McpServerConfig, ok bool) {
	servers, err := d.mcpServersInUse(workspaceID)
	if err != nil {
		d.logger().Warn("shared mcp servers unavailable", "workspaceId", workspaceID, "err", err)
		return srv, cfg, false
	}
	if srv, ok = servers[name]; !ok || srv.Scope != scope {
		return srv, cfg, false
	}
	cfg, _ = protocol.ExpandMcpSecrets(srv.Config, d.workspaceSecretEnv(workspaceID))
	return srv, cfg, true
}

// sharedMcpServers are the servers a session of a workspace gets besides its own.
func (d *Daemon) sharedMcpServers(workspaceID, sessionID string) map[string]protocol.McpServerConfig {
	servers, err := d.mcpServersInUse(workspaceID)
	if err != nil {
		d.logger().Warn("shared mcp servers unavailable", "workspaceId", workspaceID, "err", err)
	}
	if len(servers) == 0 {
		return nil
	}
	out := make(map[string]protocol.McpServerConfig, len(servers))
	env := d.workspaceSecretEnv(workspaceID)
	for _, srv := range servers {
		cfg, missing := protocol.ExpandMcpSecrets(srv.Config, env)
		if len(missing) > 0 {
			d.logger().Warn("mcp server names a secret that does not exist", "server", srv.Name, "secrets", missing)
		}
		if g, err := d.mcpGrantOf(srv, cfg.URL); err != nil {
			d.logger().Warn("mcp sign-in unavailable", "server", srv.Name, "err", err)
		} else if g != nil {
			cfg = d.signedInMcpServer(srv, sessionID)
		}
		out[srv.Name] = cfg
	}
	return out
}
