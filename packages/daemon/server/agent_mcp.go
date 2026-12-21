//go:build !js

package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/daemon/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// agentMCPHandler serves /mcp/agents. A request carrying ?callerAgentId= and that agent's capability token is the agent itself calling, and is accepted even when the daemon has a password; anything else is an outside client authenticated by serveExternalMCP and has no caller.
func (d *Daemon) agentMCPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callerID := strings.TrimSpace(r.URL.Query().Get("callerAgentId"))
		if callerID == "" {
			d.serveExternalMCP(w, r)
			return
		}
		token := ""
		if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			token = strings.TrimSpace(auth[7:])
		}
		if !d.agents.VerifyAgentToken(callerID, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		d.mcp.ServeHTTP(w, r.WithContext(mcp.WithCaller(r.Context(), callerID)))
	})
}

// configureAgentTools points launched agents at this daemon's MCP endpoint once the listen address is known.
func (d *Daemon) configureAgentTools() {
	d.agents.SetRuntimeTools(agent.RuntimeTools{
		MCPURL: "http://" + loopbackAddr(d.listenAddr) + agent.KajiMCPPath,
		Enabled: func(providerID string, agentOptIn bool) bool {
			cfg := d.cfgMgr.Config()
			if !cfg.InjectKajiTools && !agentOptIn {
				return false
			}
			return cfg.KajiToolsPolicyFor(providerID).ToolsEnabled()
		},
		AskTimeout: func() time.Duration {
			return time.Duration(d.cfgMgr.Config().AskParentTimeoutMinutes) * time.Minute
		},
	})
}

// scheduleNotifyAvailable reports whether an agent of providerID (agentID "" for one a schedule is about to create) is offered the schedule_notify tool: the Kaji MCP server reaches it, the schedules tool group is on and the provider's tool policy keeps the tool.
func (d *Daemon) scheduleNotifyAvailable(providerID, agentID string) bool {
	cfg := d.cfgMgr.Config()
	if providerID == "" {
		providerID = "demo"
	}
	return cfg.KajiToolGroupEnabled(protocol.KajiToolGroupSchedules) &&
		cfg.KajiToolsPolicyFor(providerID).ToolEnabled("schedule_notify") &&
		d.agents.KajiToolsOffered(providerID, agentID)
}

// loopbackAddr rewrites a wildcard listen address to the loopback address of the same family, which agents on this machine can always reach.
func loopbackAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	ip := net.ParseIP(host)
	switch {
	case host == "" || (ip != nil && ip.IsUnspecified() && ip.To4() != nil):
		host = "127.0.0.1"
	case ip != nil && ip.IsUnspecified():
		host = "::1"
	}
	return net.JoinHostPort(host, port)
}

// daemonOps adapts the daemon's subsystems to the agent MCP tools.
type daemonOps struct{ d *Daemon }

var _ mcp.DaemonOps = daemonOps{}

func (o daemonOps) CreateWorkspace(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	return o.d.createWorkspace(ctx, req)
}

func (o daemonOps) RenameWorkspace(workspaceID, title string) (protocol.Workspace, error) {
	return o.d.renameWorkspace(workspaceID, title)
}

func (o daemonOps) RegenerateWorkspaceTitle(ctx context.Context, workspaceID string, force bool) (protocol.Workspace, error) {
	return o.d.regenerateWorkspaceTitle(ctx, workspaceID, force)
}

func (o daemonOps) ArchiveWorkspace(ctx context.Context, workspaceID string, removeWorktree bool) (protocol.Workspace, error) {
	ws, ok, err := o.d.store.GetWorkspace(workspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if !ok {
		return protocol.Workspace{}, errors.New("workspace not found")
	}
	if removeWorktree && ws.Kind == protocol.WorkspaceKindWorktree {
		if proj, pok, _ := o.d.store.GetProject(ws.ProjectID); pok {
			if err := o.d.git.RemoveWorktree(ctx, proj.Path, ws.Cwd, false); err != nil {
				return protocol.Workspace{}, err
			}
		}
	}
	now := time.Now().UTC()
	ws.Archived = true
	ws.ArchivedAt = &now
	ws.SnoozedUntil = nil
	saved, err := o.d.store.SaveWorkspace(ws)
	if err == nil {
		o.d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	}
	return saved, err
}

func (o daemonOps) SetWorkspaceSnooze(req protocol.WorkspaceSnoozeRequest) (protocol.Workspace, error) {
	return o.d.setWorkspaceSnooze(req)
}

func (o daemonOps) SetWorkspaceStatus(req protocol.WorkspaceStatusRequest) (protocol.Workspace, error) {
	return o.d.setWorkspaceStatus(req)
}

func (o daemonOps) SetWorkspaceMute(req protocol.WorkspaceMuteRequest) (protocol.Workspace, error) {
	return o.d.setWorkspaceMute(req)
}

func (o daemonOps) EditWorkspaceLabels(req protocol.WorkspaceLabelsEditRequest) (protocol.WorkspaceLabelsEditResponse, error) {
	return o.d.editWorkspaceLabels(req)
}

func (o daemonOps) ListTerminals(workspaceID string) []protocol.TerminalInfo {
	return o.d.terminals.List(workspaceID)
}

func (o daemonOps) CreateTerminal(req protocol.CreateTerminalRequest) (protocol.TerminalInfo, error) {
	if req.Cwd == "" && req.WorkspaceID != "" {
		if ws, ok, _ := o.d.store.GetWorkspace(req.WorkspaceID); ok {
			req.Cwd = ws.Cwd
		}
	}
	var profile *protocol.TerminalProfile
	if env := o.d.withWorkspaceSecrets(req.WorkspaceID, o.d.mergedWorkspaceEnv(req.WorkspaceID, req.Cwd)); len(env) > 0 {
		profile = &protocol.TerminalProfile{Env: env}
	}
	return o.d.terminals.Create(req, profile)
}

func (o daemonOps) KillTerminal(terminalID string) error { return o.d.terminals.Kill(terminalID) }

func (o daemonOps) CaptureTerminal(terminalID string) (string, error) {
	out, err := o.d.terminals.Capture(terminalID)
	return o.d.secretRedactor(o.d.terminalWorkspaceID(terminalID)).Redact(out), err
}

func (o daemonOps) WriteTerminal(terminalID string, data []byte) error {
	return o.d.terminals.WriteInput(terminalID, data)
}

func (o daemonOps) ListScripts(workspaceID, cwd string) []protocol.ScriptStatus {
	return o.d.scripts.ListStatuses(workspaceID, cwd)
}

func (o daemonOps) StartScript(workspaceID, cwd, scriptID string) (protocol.ScriptStatus, error) {
	return o.d.scripts.StartWithEnv(workspaceID, cwd, scriptID, o.d.withWorkspaceSecrets(workspaceID, o.d.mergedWorkspaceEnv(workspaceID, cwd)))
}

func (o daemonOps) StopScript(workspaceID, scriptID string) error {
	return o.d.scripts.Stop(workspaceID, scriptID)
}

func (o daemonOps) ListSchedules() ([]protocol.Schedule, error) { return o.d.schedules.List() }

func (o daemonOps) CreateSchedule(sc protocol.Schedule) (protocol.Schedule, error) {
	return o.d.schedules.Create(sc)
}

func (o daemonOps) UpdateSchedule(sc protocol.Schedule) (protocol.Schedule, error) {
	return o.d.schedules.Update(sc)
}

func (o daemonOps) DeleteSchedule(id string) error { return o.d.schedules.Delete(id) }

func (o daemonOps) ScheduleLogs(id string, limit int) ([]protocol.ScheduleRun, error) {
	return o.d.schedules.Logs(id, limit)
}

func (o daemonOps) RunScheduleOnce(id string) (protocol.ScheduleRun, error) {
	return o.d.schedules.RunOnce(id)
}

func (o daemonOps) ScheduleWebhookEndpoint(scheduleID string) (protocol.WebhookEndpoint, bool, error) {
	return o.d.scheduleWebhookEndpoint(scheduleID)
}

func (o daemonOps) NotifyScheduleRun(agentID, message string) (protocol.ScheduleRun, error) {
	return o.d.schedules.Notify(agentID, message)
}

func (o daemonOps) ProviderSnapshots(ctx context.Context) []protocol.ProviderSnapshotEntry {
	return o.d.providers.Snapshots(ctx)
}

// Config returns the daemon's current configuration.
func (d *Daemon) Config() protocol.DaemonConfig { return d.cfgMgr.Config() }
