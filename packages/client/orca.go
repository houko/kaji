package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetWorkspaceBoardStatus updates a workspace's Orca-style Kanban board column.
func (c *Client) SetWorkspaceBoardStatus(ctx context.Context, workspaceID string, status protocol.WorkspaceBoardStatus) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceBoardStatusReq, protocol.WorkspaceBoardStatusRequest{
		WorkspaceID: workspaceID,
		Status:      status,
	}, &out)
	return out, err
}

// GetWorkspaceEnv returns the merged per-workspace environment variables (.env + stored overrides).
func (c *Client) GetWorkspaceEnv(ctx context.Context, workspaceID string) (protocol.WorkspaceEnvResponse, error) {
	var out protocol.WorkspaceEnvResponse
	err := c.Call(ctx, protocol.MsgWorkspaceEnvGetReq, protocol.WorkspaceEnvRequest{
		WorkspaceID: workspaceID,
	}, &out)
	return out, err
}

// SetWorkspaceEnv replaces the variables kept in Kaji or, with SyncDotEnv, moves the given ones into the .env file, which then holds them alone. With Names it changes only those variables and keeps the others as the daemon has them by then.
func (c *Client) SetWorkspaceEnv(ctx context.Context, req protocol.WorkspaceEnvRequest) (protocol.WorkspaceEnvResponse, error) {
	var out protocol.WorkspaceEnvResponse
	err := c.Call(ctx, protocol.MsgWorkspaceEnvSetReq, req, &out)
	return out, err
}

// ListListeningPorts discovers active local TCP listeners matched to workspaces.
func (c *Client) ListListeningPorts(ctx context.Context, workspaceID, cwd string) ([]protocol.ListeningPort, error) {
	var out []protocol.ListeningPort
	err := c.Call(ctx, protocol.MsgPortsListReq, protocol.PortsListRequest{
		WorkspaceID: workspaceID,
		Cwd:         cwd,
	}, &out)
	return out, err
}

// LaunchArena spins up N isolated Git worktrees + concurrent sessions for one prompt.
func (c *Client) LaunchArena(ctx context.Context, req protocol.ArenaLaunchRequest) (protocol.ArenaLaunchResponse, error) {
	var out protocol.ArenaLaunchResponse
	if len(req.Rules) > 0 && !c.ServerInfo().Features.TaskRules {
		return out, errRulesUnsupported
	}
	err := c.Call(ctx, protocol.MsgArenaLaunchReq, req, &out)
	return out, err
}

// AdoptArenaWinner merges the winning worktree branch back into the base repo and optionally archives losers.
func (c *Client) AdoptArenaWinner(ctx context.Context, winnerWorkspaceID string, archiveLosers bool) (protocol.ArenaAdoptResponse, error) {
	var out protocol.ArenaAdoptResponse
	err := c.Call(ctx, protocol.MsgArenaAdoptReq, protocol.ArenaAdoptRequest{
		WinnerWorkspaceID: winnerWorkspaceID,
		ArchiveLosers:     archiveLosers,
	}, &out)
	return out, err
}

// ListForgeIssues lists issues of cwd's forge repository (GitHub, GitLab, Gitea, Forgejo, or Codeberg).
func (c *Client) ListForgeIssues(ctx context.Context, cwd, state string, limit int) ([]protocol.ForgeIssue, error) {
	var out []protocol.ForgeIssue
	err := c.Call(ctx, protocol.MsgForgeIssueListReq, protocol.ForgeIssueListRequest{
		Cwd:   cwd,
		State: state,
		Limit: limit,
	}, &out)
	return out, err
}

// ListLinearIssues returns open Linear issues for the configured Linear account.
func (c *Client) ListLinearIssues(ctx context.Context, state string, limit int) ([]protocol.ForgeIssue, error) {
	var out []protocol.ForgeIssue
	err := c.Call(ctx, protocol.MsgLinearIssueListReq, map[string]any{"state": state, "limit": limit}, &out)
	return out, err
}

// ListJiraIssues returns issues from the configured Jira instance.
func (c *Client) ListJiraIssues(ctx context.Context, state string, limit int) ([]protocol.ForgeIssue, error) {
	var out []protocol.ForgeIssue
	err := c.Call(ctx, protocol.MsgJiraIssueListReq, map[string]any{"state": state, "limit": limit}, &out)
	return out, err
}

// RunArenaCheck runs an arena entry's check again; the workspace update tells its outcome.
func (c *Client) RunArenaCheck(ctx context.Context, workspaceID string) error {
	return c.Call(ctx, protocol.MsgArenaCheckReq, protocol.ArenaCheckRequest{WorkspaceID: workspaceID}, nil)
}

// ArenaStandings says how the agents did in the decided arenas of a project, or of all projects with an empty id.
func (c *Client) ArenaStandings(ctx context.Context, projectID string) ([]protocol.ArenaStanding, error) {
	var out []protocol.ArenaStanding
	return out, c.Call(ctx, protocol.MsgArenaStandingsReq, protocol.ArenaStandingsRequest{ProjectID: projectID}, &out)
}
