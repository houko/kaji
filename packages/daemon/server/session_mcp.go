//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionMCPHandler serves /mcp/sessions. A request carrying ?callerSessionId= and that session's capability token is the session itself calling, and is accepted even when the daemon has a password; anything else is an outside client authenticated by serveExternalMCP and has no caller.
func (d *Daemon) sessionMCPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callerID := strings.TrimSpace(r.URL.Query().Get("callerSessionId"))
		if callerID == "" {
			d.serveExternalMCP(w, r)
			return
		}
		token := ""
		if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			token = strings.TrimSpace(auth[7:])
		}
		if !d.sessions.VerifySessionToken(callerID, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		d.mcp.ServeHTTP(w, r.WithContext(mcp.WithCaller(r.Context(), callerID)))
	})
}

// configureSessionTools points launched sessions at this daemon's MCP endpoint once the listen address is known.
func (d *Daemon) configureSessionTools() {
	d.sessions.SetRuntimeTools(session.RuntimeTools{
		MCPURL: "http://" + loopbackAddr(d.listenAddr) + session.KajiMCPPath,
		Enabled: func(providerID string, sessionOptIn bool) bool {
			cfg := d.cfgMgr.Config()
			if !cfg.InjectKajiTools && !sessionOptIn {
				return false
			}
			return cfg.KajiToolsPolicyFor(providerID).ToolsEnabled()
		},
		AskTimeout: func() time.Duration {
			return time.Duration(d.cfgMgr.Config().AskParentTimeoutMinutes) * time.Minute
		},
	})
}

// scheduleNotifyAvailable reports whether a session of providerID (sessionID "" for one a schedule is about to create) is offered the schedule_notify tool: the Kaji MCP server reaches it, the schedules tool group is on and the provider's tool policy keeps the tool.
func (d *Daemon) scheduleNotifyAvailable(providerID, sessionID string) bool {
	cfg := d.cfgMgr.Config()
	return cfg.KajiToolGroupEnabled(protocol.KajiToolGroupSchedules) &&
		cfg.KajiToolsPolicyFor(providerID).ToolEnabled("schedule_notify") &&
		d.sessions.KajiToolsOffered(providerID, sessionID)
}

// loopbackAddr rewrites a wildcard listen address to the loopback address of the same family, which sessions on this machine can always reach.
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

// daemonOps adapts the daemon's subsystems to the session MCP tools.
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

// ArchiveWorkspace archives a workspace the way the user does. Files that only its worktree holds are the user's to give up: the archive is refused while there are any, and changes nothing. git's own refusal of a worktree with changes would come only from the removal in the background, with everything stopped by then.
func (o daemonOps) ArchiveWorkspace(ctx context.Context, workspaceID string, removeWorktree bool) (protocol.Workspace, error) {
	ws, ok, err := o.d.store.GetWorkspace(workspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if !ok {
		return protocol.Workspace{}, errors.New("workspace not found")
	}
	const askUser = "nothing was archived; ask the user to archive it in Kaji, or archive it without removeWorktree"
	// What a deletion that broke off left of a worktree looks changed; the next attempt tells that apart itself.
	partial := ws.WorktreeRemovalError != nil && ws.WorktreeRemovalError.Partial
	if removeWorktree && ws.Kind == protocol.WorkspaceKindWorktree && isDir(ws.Cwd) && !partial && !o.d.worktreeUsedByOtherWorkspace(ws) {
		switch st := o.d.git.WorktreeCleanupState(ctx, ws.Cwd, ws.BaseBranch); {
		case !st.Known:
			return protocol.Workspace{}, fmt.Errorf("git could not tell whether worktree %s has uncommitted changes: %s", filepath.Base(ws.Cwd), askUser)
		case st.Status.Dirty || len(st.Status.ConflictFiles) > 0:
			return protocol.Workspace{}, fmt.Errorf("worktree %s has uncommitted changes or new files: %s", filepath.Base(ws.Cwd), askUser)
		case st.Status.Branch == "(detached)" && st.Unpushed > 0:
			// No branch keeps them once the worktree is gone.
			return protocol.Workspace{}, fmt.Errorf("worktree %s is on no branch and has commits that may exist nowhere else: %s", filepath.Base(ws.Cwd), askUser)
		}
	}
	saved, err := o.d.archiveWorkspace(ws, removeWorktree, false)
	var atRisk *protocol.AtRiskLocalFilesError
	if errors.As(err, &atRisk) {
		if atRisk.Files.Total == 0 {
			return protocol.Workspace{}, fmt.Errorf("worktree %s may hold files that git ignores and the main checkout lacks (the check did not finish): %s", filepath.Base(ws.Cwd), askUser)
		}
		return protocol.Workspace{}, fmt.Errorf("worktree %s has %d file(s) that git ignores and the main checkout lacks (%s): %s", filepath.Base(ws.Cwd), atRisk.Files.Total, strings.Join(atRisk.Files.Sample(20), ", "), askUser)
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
	if err := o.d.setTerminalCwd(&req); err != nil {
		return protocol.TerminalInfo{}, err
	}
	var profile *protocol.TerminalProfile
	if env := o.d.workspaceProcessEnv(req.WorkspaceID, req.Cwd); len(env) > 0 {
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

func (o daemonOps) ListScripts(workspaceID, cwd string) ([]protocol.ScriptStatus, error) {
	return o.d.scripts.ListStatuses(workspaceID, cwd)
}

func (o daemonOps) StartScript(workspaceID, cwd, scriptID string) (protocol.ScriptStatus, error) {
	if err := o.d.assertWorkspaceAutomationAllowed(workspaceID, cwd); err != nil {
		return protocol.ScriptStatus{}, err
	}
	return o.d.scripts.StartWithEnv(workspaceID, cwd, scriptID, o.d.workspaceProcessEnv(workspaceID, cwd))
}

func (o daemonOps) StopScript(workspaceID, cwd, scriptID string) error {
	return o.d.scripts.Stop(workspaceID, cwd, scriptID)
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

func (o daemonOps) NotifyScheduleRun(sessionID, message string) (protocol.ScheduleRun, error) {
	return o.d.schedules.Notify(sessionID, message)
}

func (o daemonOps) ProviderSnapshots(ctx context.Context) []protocol.ProviderSnapshotEntry {
	return o.d.providers.Snapshots(ctx)
}

// Config returns the daemon's current configuration.
func (d *Daemon) Config() protocol.DaemonConfig { return d.cfgMgr.Config() }
