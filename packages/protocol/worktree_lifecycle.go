package protocol

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// WorktreeTimeout is how long a request that may check out a worktree is waited for. The host answers as soon as it is done or has failed. It gives git thirty minutes for the checkout, and a restore first lets a deletion of the worktree that has begun end, which may take ten.
const WorktreeTimeout = 45 * time.Minute

// PlacedWorktreeTimeout is WorktreeTimeout for a request with a Placement, whose host may have to clone the project first.
const PlacedWorktreeTimeout = WorktreeTimeout + GitCloneTimeout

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
	MsgWorkspaceArchiveInspectReq   = "workspace.archive.inspect.request"
	MsgWorkspaceArchiveInspectResp  = "workspace.archive.inspect.response"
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
	// SharedDirectories reports each configured shared directory: linked from the main checkout, or skipped with a reason.
	SharedDirectories []WorktreeSharedDirectory `json:"sharedDirectories,omitempty"`
}

// WorktreeSharedDirectory is the outcome of sharing one gitignored directory of the main checkout with a worktree through a symlink (Orca worktree.sharedDirectories).
type WorktreeSharedDirectory struct {
	Path   string `json:"path"`
	Linked bool   `json:"linked"`
	// Reason says why an entry was skipped: one of the SharedDirSkip* values.
	Reason string `json:"reason,omitempty"`
}

// ProjectUpdateResponse is the saved project.
type ProjectUpdateResponse struct {
	Project
	// UnlinkedPaths are the shared paths that a worktree made now would get no link to.
	UnlinkedPaths []WorktreeSharedDirectory `json:"unlinkedPaths,omitempty"`
}

// Reasons a shared directory entry is not linked into a worktree.
const (
	SharedDirSkipUnsafe       = "unsafe_path"
	SharedDirSkipMissing      = "missing"
	SharedDirSkipNotDirectory = "not_directory"
	SharedDirSkipNotIgnored   = "not_ignored"
	SharedDirSkipExists       = "exists"
	SharedDirSkipFailed       = "failed"
)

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

// ArchiveErrAtRiskLocalFiles is the error code of an archive refused because the worktree holds gitignored files that exist nowhere else (an edited .env, a local database).
const ArchiveErrAtRiskLocalFiles = "at_risk_local_files"

// AtRiskLocalFiles lists the gitignored files `git worktree remove` would delete that the main checkout has no identical copy of (Orca WorktreeAtRiskLocalFiles). Regenerable output such as node_modules and shared directory links never counts.
type AtRiskLocalFiles struct {
	// Unsaved holds worktree-relative paths, .env files first; a directory ends in "/". It is capped, so Total can be larger.
	Unsaved []string `json:"unsaved,omitempty"`
	// Unknown is true when a time, size or path budget cut the check short, so more files may be at risk.
	Unknown bool `json:"unknown,omitempty"`
	Total   int  `json:"total"`
}

// Risky reports whether removing the worktree may lose local files.
func (a AtRiskLocalFiles) Risky() bool { return a.Total > 0 || a.Unknown }

// Sample returns up to n of the unsaved paths for a confirmation prompt.
func (a AtRiskLocalFiles) Sample(n int) []string {
	if len(a.Unsaved) <= n {
		return a.Unsaved
	}
	return a.Unsaved[:n]
}

// AtRiskLocalFilesError refuses an archive that would delete AtRiskLocalFiles; archiving with force deletes them.
type AtRiskLocalFilesError struct {
	Path  string           `json:"path"`
	Files AtRiskLocalFiles `json:"files"`
}

func (e *AtRiskLocalFilesError) Error() string {
	name := filepath.Base(e.Path)
	if e.Files.Total == 0 {
		return fmt.Sprintf("worktree %s may hold local files that are not in the main checkout (the check did not finish); archive with force to delete it anyway", name)
	}
	return fmt.Sprintf("worktree %s has %d local file(s) that are not in the main checkout (%s); archive with force to delete them", name, e.Files.Total, strings.Join(e.Files.Sample(3), ", "))
}

// NestedRepositories is the work that removing a worktree would delete with the repositories in its untracked and gitignored folders. Paths are relative to the worktree.
type NestedRepositories struct {
	// Unsaved are repositories with changes, stashes or commits that are nowhere else.
	Unsaved []string `json:"unsaved,omitempty"`
	// Unreadable are repositories git could not read.
	Unreadable []string `json:"unreadable,omitempty"`
	// Unknown is true when the search did not finish, so there may be more.
	Unknown bool `json:"unknown,omitempty"`
}

// Risky reports whether removing the worktree may lose the work of a repository inside it.
func (n NestedRepositories) Risky() bool {
	return len(n.Unsaved) > 0 || len(n.Unreadable) > 0 || n.Unknown
}

// NestedRepositoriesError refuses the removal of a worktree that would delete the work of a repository inside it; force deletes it.
type NestedRepositoriesError struct {
	Path         string             `json:"path"`
	Repositories NestedRepositories `json:"repositories"`
}

func (e *NestedRepositoriesError) Error() string {
	var why string
	switch {
	case len(e.Repositories.Unsaved) > 0:
		why = fmt.Sprintf("holds another repository with changes or commits that are nowhere else (%s); push them", strings.Join(e.Repositories.Unsaved, ", "))
	case len(e.Repositories.Unreadable) > 0:
		why = fmt.Sprintf("holds another repository that git cannot read (%s); look there", strings.Join(e.Repositories.Unreadable, ", "))
	default:
		why = "could not be searched to the end for other repositories; look there"
	}
	return fmt.Sprintf("worktree %s %s, or remove it with force", filepath.Base(e.Path), why)
}

// WorkspaceArchiveInspectRequest addresses the workspace a client is about to archive.
type WorkspaceArchiveInspectRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// WorkspaceArchiveInspection answers workspace.archive.inspect: what archiving a worktree workspace with removal would delete.
type WorkspaceArchiveInspection struct {
	WorkspaceID string           `json:"workspaceId"`
	LocalFiles  AtRiskLocalFiles `json:"localFiles"`
	// UncommittedChanges is set when the worktree holds work git has not committed; removing it is refused without force.
	UncommittedChanges bool `json:"uncommittedChanges,omitempty"`
}

// WorktreeRemovalError is a deletion of an archived workspace's worktree that failed. Archiving the workspace again with removeWorktree tries it again.
type WorktreeRemovalError struct {
	// Message is what teardown or git said.
	Message string `json:"message"`
	// Partial is set when the deletion had begun, so files of the worktree may be gone; otherwise nothing was deleted.
	Partial bool `json:"partial,omitempty"`
	// Force is whether the deletion was to take uncommitted work along, for the next attempt to ask for the same.
	Force bool      `json:"force,omitempty"`
	At    time.Time `json:"at"`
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
	// WorktreeRemovalError is why the archived workspace's worktree is still on disk although it was to be deleted.
	WorktreeRemovalError *WorktreeRemovalError `json:"worktreeRemovalError,omitempty"`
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
