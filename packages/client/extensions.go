package client

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Workspace Labels ---

func (c *Client) DeleteLabel(ctx context.Context, labelID string) error {
	return c.Call(ctx, protocol.MsgLabelDeleteReq, map[string]string{"labelId": labelID}, nil)
}

// --- Session Search & Queue ---

func (c *Client) SearchChats(ctx context.Context, req protocol.SearchSessionsRequest) (protocol.SearchSessionsResponse, error) {
	var out protocol.SearchSessionsResponse
	err := c.Call(ctx, protocol.MsgSessionSearchReq, req, &out)
	return out, err
}

// FindSessions lists the sessions that touched files matching req.Path, newest first.
func (c *Client) FindSessions(ctx context.Context, req protocol.FindSessionsRequest) (protocol.FindSessionsResponse, error) {
	var out protocol.FindSessionsResponse
	err := c.Call(ctx, protocol.MsgSessionFindByFileReq, req, &out)
	return out, err
}

// SessionFiles lists the files a session wrote or edited, the last changed first.
func (c *Client) SessionFiles(ctx context.Context, sessionID string) (protocol.SessionFilesResponse, error) {
	var out protocol.SessionFilesResponse
	err := c.Call(ctx, protocol.MsgSessionFilesReq, protocol.SessionFilesRequest{SessionID: sessionID}, &out)
	return out, err
}

func (c *Client) RemoveQueuedMessage(ctx context.Context, sessionID, messageID string) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgSessionQueueRemoveReq, protocol.QueueRemoveRequest{SessionID: sessionID, MessageID: messageID}, &out)
	return out, err
}

func (c *Client) ReorderQueuedMessages(ctx context.Context, sessionID string, messageIDs []string) (protocol.SessionSnapshot, error) {
	return c.ReorderQueue(ctx, protocol.QueueReorderRequest{SessionID: sessionID, MessageIDs: messageIDs})
}

func (c *Client) ReorderQueue(ctx context.Context, req protocol.QueueReorderRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgSessionQueueReorderReq, req, &out)
	return out, err
}

func (c *Client) SendQueuedMessageNow(ctx context.Context, sessionID, messageID string) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgSessionQueueSendNowReq, protocol.QueueSendNowRequest{SessionID: sessionID, MessageID: messageID}, &out)
	return out, err
}

func (c *Client) AnswerQuestion(ctx context.Context, req protocol.QuestionAnswerRequest) error {
	return c.Call(ctx, protocol.MsgSessionQuestionAnswerReq, req, nil)
}

// --- Profiles & Skills ---

func (c *Client) ListProfiles(ctx context.Context) ([]protocol.SessionProfile, error) {
	var out []protocol.SessionProfile
	err := c.Call(ctx, protocol.MsgProfileListReq, nil, &out)
	return out, err
}

func (c *Client) SaveProfile(ctx context.Context, p protocol.SessionProfile) (protocol.SessionProfile, error) {
	var out protocol.SessionProfile
	err := c.Call(ctx, protocol.MsgProfileSaveReq, p, &out)
	return out, err
}

func (c *Client) DeleteProfile(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgProfileDeleteReq, map[string]string{"id": id}, nil)
}

func (c *Client) ListSkills(ctx context.Context, cwd string) ([]protocol.AgentSkill, error) {
	var out []protocol.AgentSkill
	err := c.Call(ctx, protocol.MsgSkillListReq, map[string]string{"cwd": cwd}, &out)
	return out, err
}

// --- Provider Install & Updates ---

// CheckProviderUpdates looks for newer releases of every installed provider CLI. Without force, results of the last hour are used, and a daemon that was told not to look by itself does not.
func (c *Client) CheckProviderUpdates(ctx context.Context, force bool) ([]protocol.ProviderSnapshotEntry, error) {
	var out []protocol.ProviderSnapshotEntry
	err := c.Call(ctx, protocol.MsgProviderCheckUpdatesReq, protocol.ProviderTargetRequest{Force: force}, &out)
	return out, err
}

func (c *Client) InstallProvider(ctx context.Context, provider string) (string, error) {
	var out struct {
		Output string `json:"output"`
	}
	err := c.Call(ctx, protocol.MsgProviderInstallReq, map[string]string{"provider": provider}, &out)
	return out.Output, err
}

// --- Forge, Clone & Worktrees ---

// ListGitHubPRs lists change requests of cwd's forge repository (GitHub, GitLab, Gitea, Forgejo, or Codeberg).
func (c *Client) ListGitHubPRs(ctx context.Context, cwd, state string) ([]protocol.PullRequestInfo, error) {
	var out []protocol.PullRequestInfo
	err := c.Call(ctx, protocol.MsgForgePRListReq, map[string]string{"cwd": cwd, "state": state}, &out)
	return out, err
}

func (c *Client) GetPRChecks(ctx context.Context, cwd string, number int) (*protocol.PullRequestInfo, error) {
	var out protocol.PullRequestInfo
	err := c.Call(ctx, protocol.MsgForgePRChecksReq, map[string]any{"cwd": cwd, "number": number}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SearchGitHubRepos(ctx context.Context, query string, limit int) ([]protocol.ForgeRepoSummary, error) {
	var out []protocol.ForgeRepoSummary
	err := c.Call(ctx, protocol.MsgForgeRepoSearchReq, map[string]any{"query": query, "limit": limit}, &out)
	return out, err
}

func (c *Client) CloneRepo(ctx context.Context, repo, targetDir, proto string) (string, *protocol.Project, error) {
	var out struct {
		Path    string            `json:"path"`
		Project *protocol.Project `json:"project"`
	}
	err := c.Call(ctx, protocol.MsgGitCloneReq, map[string]string{
		"repo":      repo,
		"targetDir": targetDir,
		"protocol":  proto,
	}, &out)
	return out.Path, out.Project, err
}

func (c *Client) ListWorktrees(ctx context.Context, cwd string) ([]protocol.WorktreeEntry, error) {
	var out []protocol.WorktreeEntry
	err := c.Call(ctx, protocol.MsgWorktreeListReq, map[string]string{"cwd": cwd}, &out)
	return out, err
}

func (c *Client) CreateWorktree(ctx context.Context, repoRoot, branch, baseBranch, targetDir string) (string, error) {
	var out struct {
		Path string `json:"path"`
	}
	err := c.Call(ctx, protocol.MsgWorktreeCreateReq, map[string]string{
		"repoRoot":   repoRoot,
		"branch":     branch,
		"baseBranch": baseBranch,
		"targetDir":  targetDir,
	}, &out)
	return out.Path, err
}

func (c *Client) RemoveWorktree(ctx context.Context, repoRoot, worktreeDir string, force bool) error {
	return c.Call(ctx, protocol.MsgWorktreeRemoveReq, map[string]any{
		"repoRoot":    repoRoot,
		"worktreeDir": worktreeDir,
		"force":       force,
	}, nil)
}

// --- Usage Dashboard ---

func (c *Client) UsageSnapshot(ctx context.Context, refresh bool) ([]protocol.UsageSnapshot, error) {
	var out []protocol.UsageSnapshot
	err := c.Call(ctx, protocol.MsgUsageSnapshotReq, map[string]bool{"refresh": refresh}, &out)
	return out, err
}

// UsageHistory returns what the daemon's sessions used in the periods that begin at starts, oldest first.
func (c *Client) UsageHistory(ctx context.Context, starts []time.Time) (protocol.UsageHistory, error) {
	var out protocol.UsageHistory
	err := c.Call(ctx, protocol.MsgUsageHistoryReq, protocol.UsageHistoryRequest{Starts: starts}, &out)
	return out, err
}

// --- Plugin Settings & RPC ---

func (c *Client) GetPluginSettings(ctx context.Context, pluginID string) (map[string]any, error) {
	var out map[string]any
	err := c.Call(ctx, protocol.MsgPluginSettingsGetReq, map[string]string{"pluginId": pluginID}, &out)
	return out, err
}

func (c *Client) SavePluginSettings(ctx context.Context, pluginID string, values map[string]any) error {
	return c.Call(ctx, protocol.MsgPluginSettingsSetReq, map[string]any{"pluginId": pluginID, "values": values}, nil)
}

func (c *Client) InvokePlugin(ctx context.Context, pluginID, method string, params map[string]any) (map[string]any, error) {
	var out map[string]any
	err := c.Call(ctx, protocol.MsgPluginInvokeReq, map[string]any{
		"pluginId": pluginID,
		"method":   method,
		"params":   params,
	}, &out)
	return out, err
}

// --- Workflows ---

func (c *Client) ListWorkflows(ctx context.Context) ([]protocol.WorkflowSpec, error) {
	var out []protocol.WorkflowSpec
	err := c.Call(ctx, protocol.MsgWorkflowListReq, nil, &out)
	return out, err
}

func (c *Client) SaveWorkflow(ctx context.Context, wf protocol.WorkflowSpec) (protocol.WorkflowSpec, error) {
	var out protocol.WorkflowSpec
	err := c.Call(ctx, protocol.MsgWorkflowSaveReq, wf, &out)
	return out, err
}

func (c *Client) DeleteWorkflow(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgWorkflowDeleteReq, map[string]string{"id": id}, nil)
}

func (c *Client) RunWorkflow(ctx context.Context, workflowID, cwd string, vars map[string]string) (protocol.WorkflowRun, error) {
	var out protocol.WorkflowRun
	err := c.Call(ctx, protocol.MsgWorkflowRunReq, map[string]any{
		"workflowId": workflowID,
		"cwd":        cwd,
		"variables":  vars,
	}, &out)
	return out, err
}

func (c *Client) ListWorkflowRuns(ctx context.Context, workflowID string, limit int) ([]protocol.WorkflowRun, error) {
	var out []protocol.WorkflowRun
	err := c.Call(ctx, protocol.MsgWorkflowRunsReq, map[string]any{"workflowId": workflowID, "limit": limit}, &out)
	return out, err
}

func (c *Client) CancelWorkflowRun(ctx context.Context, runID string) error {
	return c.Call(ctx, protocol.MsgWorkflowCancelReq, map[string]string{"runId": runID}, nil)
}

func (c *Client) ResolveWorkflowGate(ctx context.Context, runID, choice string) error {
	return c.Call(ctx, protocol.MsgWorkflowGateResolveReq, map[string]string{"runId": runID, "choice": choice}, nil)
}

// --- Tunnels ---

func (c *Client) TunnelStatus(ctx context.Context) ([]protocol.TunnelStatus, error) {
	var out []protocol.TunnelStatus
	err := c.Call(ctx, protocol.MsgTunnelStatusReq, nil, &out)
	return out, err
}

func (c *Client) StartTunnel(ctx context.Context, provider, localAddr string) (protocol.TunnelStatus, error) {
	var out protocol.TunnelStatus
	err := c.Call(ctx, protocol.MsgTunnelStartReq, map[string]string{"provider": provider, "localAddr": localAddr}, &out)
	return out, err
}

func (c *Client) StopTunnel(ctx context.Context, provider string) error {
	return c.Call(ctx, protocol.MsgTunnelStopReq, map[string]string{"provider": provider}, nil)
}

// --- Hub Hosts & Directory Sync ---

func (c *Client) ListHubHosts(ctx context.Context) ([]protocol.ConnectedHost, error) {
	var out []protocol.ConnectedHost
	err := c.Call(ctx, protocol.MsgHubHostsReq, nil, &out)
	return out, err
}

func (c *Client) AddHubHost(ctx context.Context, h protocol.ConnectedHost) (protocol.ConnectedHost, error) {
	var out protocol.ConnectedHost
	err := c.Call(ctx, protocol.MsgHubAddHostReq, h, &out)
	return out, err
}

func (c *Client) RemoveHubHost(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgHubRemoveReq, map[string]string{"id": id}, nil)
}

func (c *Client) ProbeHubHosts(ctx context.Context) ([]protocol.ConnectedHost, error) {
	var out []protocol.ConnectedHost
	err := c.Call(ctx, protocol.MsgHubProbeReq, nil, &out)
	return out, err
}

func (c *Client) SyncDirectory(ctx context.Context, req protocol.DirectorySyncRequest) (protocol.DirectorySyncResult, error) {
	var out protocol.DirectorySyncResult
	err := c.Call(ctx, protocol.MsgDirSyncReq, req, &out)
	return out, err
}

func (c *Client) DirSyncManifest(ctx context.Context, req protocol.DirSyncManifestRequest) (protocol.DirSyncManifestResponse, error) {
	var out protocol.DirSyncManifestResponse
	err := c.Call(ctx, protocol.MsgDirSyncManifestReq, req, &out)
	return out, err
}

func (c *Client) DirSyncRead(ctx context.Context, req protocol.DirSyncReadRequest) (protocol.DirSyncReadResponse, error) {
	var out protocol.DirSyncReadResponse
	err := c.Call(ctx, protocol.MsgDirSyncReadReq, req, &out)
	return out, err
}

func (c *Client) DirSyncApply(ctx context.Context, req protocol.DirSyncApplyRequest) (protocol.DirSyncApplyResponse, error) {
	var out protocol.DirSyncApplyResponse
	err := c.Call(ctx, protocol.MsgDirSyncApplyReq, req, &out)
	return out, err
}

// --- Push Notifications ---

func (c *Client) RegisterPushDevice(ctx context.Context, d protocol.PushDevice) (protocol.PushDevice, error) {
	var out protocol.PushDevice
	err := c.Call(ctx, protocol.MsgPushRegisterReq, d, &out)
	return out, err
}

func (c *Client) UnregisterPushDevice(ctx context.Context, token string) error {
	return c.Call(ctx, protocol.MsgPushUnregisterReq, map[string]string{"token": token}, nil)
}

func (c *Client) ListPushDevices(ctx context.Context) ([]protocol.PushDevice, error) {
	var out []protocol.PushDevice
	err := c.Call(ctx, protocol.MsgPushListReq, nil, &out)
	return out, err
}

func (c *Client) TestPushNotification(ctx context.Context, title, body string) (int, error) {
	var out struct {
		Sent int `json:"sent"`
	}
	err := c.Call(ctx, protocol.MsgPushTestReq, map[string]string{"title": title, "body": body}, &out)
	return out.Sent, err
}

// --- Speech / Dictation / Voice ---

func (c *Client) SpeechStatus(ctx context.Context) (protocol.SpeechStatus, error) {
	var out protocol.SpeechStatus
	err := c.Call(ctx, protocol.MsgSpeechStatusReq, nil, &out)
	return out, err
}

func (c *Client) SpeechTranscribe(ctx context.Context, req protocol.SpeechTranscribeRequest) (protocol.SpeechTranscribeResponse, error) {
	var out protocol.SpeechTranscribeResponse
	err := c.Call(ctx, protocol.MsgSpeechTranscribeReq, req, &out)
	return out, err
}

func (c *Client) SpeechSynthesize(ctx context.Context, req protocol.SpeechSynthesizeRequest) (protocol.SpeechSynthesizeResponse, error) {
	var out protocol.SpeechSynthesizeResponse
	err := c.Call(ctx, protocol.MsgSpeechSynthesizeReq, req, &out)
	return out, err
}

// --- Browser Automation Bridge ---

func (c *Client) SendBrowserResult(ctx context.Context, res protocol.BrowserCommandResult) error {
	return c.Call(ctx, protocol.MsgBrowserResultReq, res, nil)
}

func (c *Client) ExecutePluginCommand(ctx context.Context, req protocol.PluginExecCommandRequest) (protocol.PluginCommandResult, error) {
	var out protocol.PluginCommandResult
	err := c.Call(ctx, protocol.MsgPluginExecCommandReq, req, &out)
	return out, err
}

func (c *Client) SteerSession(ctx context.Context, req protocol.SteerSessionRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgSessionSteerReq, req, &out)
	return out, err
}
