package protocol

// Worktree lifecycle messages: setup progress and re-run, and recovery of archived or missing worktrees (Paseo workspace.setup.* and workspace.recovery.*).
const (
	MsgWorkspaceSetupRunReq         = "workspace.setup.run.request"
	MsgWorkspaceSetupRunResp        = "workspace.setup.run.response"
	MsgWorkspaceSetupStatusReq      = "workspace_setup_status_request"
	MsgWorkspaceSetupStatusResp     = "workspace_setup_status_response"
	MsgWorkspaceSetupProgressEvent  = "workspace_setup_progress"
	MsgWorkspaceRecoveryInspectReq  = "workspace.recovery.inspect.request"
	MsgWorkspaceRecoveryInspectResp = "workspace.recovery.inspect.response"
	MsgWorkspaceRecoveryRestoreReq  = "workspace.recovery.restore.request"
	MsgWorkspaceRecoveryRestoreResp = "workspace.recovery.restore.response"
)

// WorkspaceSetupStatus is the overall state of a workspace's worktree setup run.
type WorkspaceSetupStatus string

const (
	SetupRunning   WorkspaceSetupStatus = "running"
	SetupCompleted WorkspaceSetupStatus = "completed"
	SetupFailed    WorkspaceSetupStatus = "failed"
	// SetupBlocked means the repository's lifecycle commands have not been allowed for this project yet.
	SetupBlocked WorkspaceSetupStatus = "blocked"
)

// WorktreeSetupCommandStatus is the state of one setup command.
type WorktreeSetupCommandStatus string

const (
	SetupCommandRunning   WorktreeSetupCommandStatus = "running"
	SetupCommandCompleted WorktreeSetupCommandStatus = "completed"
	SetupCommandFailed    WorktreeSetupCommandStatus = "failed"
)

// WorktreeSetupCommand is one setup command with its (middle-truncated) output.
type WorktreeSetupCommand struct {
	Index      int                        `json:"index"`
	Command    string                     `json:"command"`
	Cwd        string                     `json:"cwd"`
	Log        string                     `json:"log"`
	Status     WorktreeSetupCommandStatus `json:"status"`
	ExitCode   *int                       `json:"exitCode"`
	DurationMs int64                      `json:"durationMs,omitempty"`
}

// WorktreeSetupDetail mirrors Paseo's worktree_setup tool-call detail.
type WorktreeSetupDetail struct {
	Type         string                 `json:"type"` // always "worktree_setup"
	WorktreePath string                 `json:"worktreePath"`
	BranchName   string                 `json:"branchName"`
	Log          string                 `json:"log"`
	Commands     []WorktreeSetupCommand `json:"commands"`
	Truncated    bool                   `json:"truncated,omitempty"`
}

// WorkspaceSetupSnapshot is the latest known setup state of a workspace.
type WorkspaceSetupSnapshot struct {
	Status WorkspaceSetupStatus `json:"status"`
	Detail WorktreeSetupDetail  `json:"detail"`
	Error  string               `json:"error,omitempty"`
	// PendingCommands lists the repository lifecycle commands awaiting approval when Status is blocked.
	PendingCommands []string `json:"pendingCommands,omitempty"`
}

// WorkspaceSetupProgress is the payload of the workspace_setup_progress event.
type WorkspaceSetupProgress struct {
	WorkspaceID string `json:"workspaceId"`
	WorkspaceSetupSnapshot
}

// WorkspaceSetupRequest addresses a workspace for setup run/status RPCs.
type WorkspaceSetupRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// WorkspaceSetupRunResponse reports whether a new setup run was started (false while one is already running).
type WorkspaceSetupRunResponse struct {
	WorkspaceID string `json:"workspaceId"`
	Started     bool   `json:"started"`
	// Allowed is true when this request approved previously blocked repository commands.
	Allowed bool `json:"allowed,omitempty"`
}

// WorkspaceSetupStatusResponse carries the cached setup snapshot, or nil when setup never ran.
type WorkspaceSetupStatusResponse struct {
	WorkspaceID string                  `json:"workspaceId"`
	Snapshot    *WorkspaceSetupSnapshot `json:"snapshot"`
}

// WorkspaceRecoveryAction is what restoring a workspace will do.
type WorkspaceRecoveryAction string

const (
	RecoveryUnarchive WorkspaceRecoveryAction = "unarchive"
	RecoveryRestore   WorkspaceRecoveryAction = "restore"
)

// WorkspaceRecoveryState is either "recoverable" (with an action) or "unavailable" (with a reason).
type WorkspaceRecoveryState struct {
	Kind          string                  `json:"kind"` // "recoverable" | "unavailable"
	WorkspaceID   string                  `json:"workspaceId"`
	WorkspaceName string                  `json:"workspaceName,omitempty"`
	Action        WorkspaceRecoveryAction `json:"action,omitempty"`
	Branch        string                  `json:"branch,omitempty"`
	// Reason is one of workspace_not_found, workspace_not_archived, project_not_found, project_directory_missing, workspace_directory_missing.
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

const (
	RecoveryKindRecoverable = "recoverable"
	RecoveryKindUnavailable = "unavailable"
)

// WorkspaceRecoveryRequest addresses a workspace for recovery RPCs.
type WorkspaceRecoveryRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// WorkspaceRecoveryRestoreResponse returns the restored workspace and what was done.
type WorkspaceRecoveryRestoreResponse struct {
	WorkspaceID string                  `json:"workspaceId"`
	Action      WorkspaceRecoveryAction `json:"action"`
	Workspace   Workspace               `json:"workspace"`
}
