package protocol

import (
	"strings"
	"time"
)

// Continuing an idle agent on another connected host, ported from T3 Code's "Continue on another machine" (apps/server/src/peer/handoff) and Cindy's task device migration (packages/device-link/src/taskMigration.ts). The source daemon estimates and packs the agent's code state (a git bundle of unpushed commits, a binary diff of tracked changes and a tar of untracked files that are not ignored) with its conversation, streams the parts over the host link with the binary file transfer frames, and asks the destination to import them into a new worktree there. A move leaves the source read-only with a link to the new agent; a copy leaves it untouched.
const (
	MsgAgentMoveEstimateReq  = "agent.move.estimate.request"
	MsgAgentMoveEstimateResp = "agent.move.estimate.response"
	MsgAgentMoveStartReq     = "agent.move.start.request"
	MsgAgentMoveStartResp    = "agent.move.start.response"
	MsgAgentMoveCancelReq    = "agent.move.cancel.request"
	MsgAgentMoveCancelResp   = "agent.move.cancel.response"
	MsgAgentMoveListReq      = "agent.move.list.request"
	MsgAgentMoveListResp     = "agent.move.list.response"
	// MsgAgentMoveProgress pushes an AgentMoveSnapshot whenever a move's phase or sent bytes change.
	MsgAgentMoveProgress = "agent.move.progress"

	// The destination host serves these to the source daemon over the host link.
	MsgAgentImportPreflightReq  = "agent.import.preflight.request"
	MsgAgentImportPreflightResp = "agent.import.preflight.response"
	MsgAgentImportReq           = "agent.import.request"
	MsgAgentImportResp          = "agent.import.response"
)

// Agent move modes: a move marks the source read-only with a link to the new agent, a copy leaves it untouched.
const (
	AgentMoveModeMove = "move"
	AgentMoveModeCopy = "copy"
)

const (
	// MaxAgentMoveBytes caps the code a move carries (bundle, diff and untracked files); above it the user is asked to push the branch first, as T3 Code's handoff cap.
	MaxAgentMoveBytes int64 = 50 << 20
	// MaxAgentMoveFiles caps the changed and untracked files a move carries, as Cindy's TASK_MIGRATION_MAX_FILES.
	MaxAgentMoveFiles = 500_000
	// MaxAgentMoveTimelineBytes caps the conversation part of a move.
	MaxAgentMoveTimelineBytes int64 = 64 << 20
)

// Agent move phases. A move can be canceled until it starts importing on the destination.
const (
	AgentMovePreparing = "preparing"
	AgentMoveSending   = "sending"
	AgentMoveImporting = "importing"
	AgentMoveDone      = "done"
	AgentMoveFailed    = "failed"
	AgentMoveCanceled  = "canceled"
)

// Reasons an agent cannot move. AgentMoveBlockProjectMissing alone is resolved by adding the project on the destination (AgentMoveRequest.AddProject), which clones the repository there.
const (
	AgentMoveBlockBusy            = "busy"
	AgentMoveBlockMoved           = "moved"
	AgentMoveBlockNotRepo         = "not_git_repo"
	AgentMoveBlockNoRemote        = "no_remote"
	AgentMoveBlockLFS             = "lfs"
	AgentMoveBlockSubmodules      = "submodules"
	AgentMoveBlockConflicts       = "conflicts"
	AgentMoveBlockTooLarge        = "too_large"
	AgentMoveBlockTooManyFiles    = "too_many_files"
	AgentMoveBlockHostOffline     = "host_offline"
	AgentMoveBlockProviderMissing = "provider_missing"
	AgentMoveBlockProjectMissing  = "project_missing"
	AgentMoveBlockBranchDiverged  = "branch_diverged"
)

// Parts of a move package, uploaded under the move's ID before the import request.
const (
	AgentMovePartBundle    = "commits.bundle"
	AgentMovePartPatch     = "changes.patch"
	AgentMovePartUntracked = "untracked.tar"
	AgentMovePartTimeline  = "timeline.json"
)

// AgentMovePartNames lists every part name a destination accepts, in upload order.
var AgentMovePartNames = []string{AgentMovePartBundle, AgentMovePartPatch, AgentMovePartUntracked, AgentMovePartTimeline}

// Labels linking a moved agent and the agent that continues it. Values are "<serverId>/<agentId>".
const (
	// LabelMovedTo marks a source agent that was moved and is read-only; LabelMovedToHost names the destination host for display.
	LabelMovedTo     = "kaji.moved-to"
	LabelMovedToHost = "kaji.moved-to-host"
	// LabelContinuedFrom marks an agent imported from another host.
	LabelContinuedFrom = "kaji.continued-from"
)

// AgentMoveLink formats a "<serverId>/<agentId>" label value.
func AgentMoveLink(serverID, agentID string) string { return serverID + "/" + agentID }

// ParseAgentMoveLink splits a "<serverId>/<agentId>" label value.
func ParseAgentMoveLink(v string) (serverID, agentID string, ok bool) {
	serverID, agentID, ok = strings.Cut(v, "/")
	return serverID, agentID, ok && serverID != "" && agentID != ""
}

// AgentMovedTo returns where a moved agent continues; ok is false for an agent that was not moved.
func AgentMovedTo(a AgentSnapshot) (serverID, agentID, hostName string, ok bool) {
	serverID, agentID, ok = ParseAgentMoveLink(a.Labels[LabelMovedTo])
	return serverID, agentID, a.Labels[LabelMovedToHost], ok
}

// AgentMoveRequest estimates or starts moving (or copying) an idle agent to a connected host. HostID is the connected host's ID or serverId.
type AgentMoveRequest struct {
	AgentID string `json:"agentId"`
	HostID  string `json:"hostId"`
	Mode    string `json:"mode,omitempty"`
	// AddProject clones the repository on the destination when no project there has the same remote.
	AddProject bool `json:"addProject,omitempty"`
}

// AgentMoveBlocker is one reason an agent cannot move; Detail carries the specifics (the branch, the sizes) in English.
type AgentMoveBlocker struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// AgentMoveSkipped is an untracked entry a move leaves behind.
type AgentMoveSkipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// MaxAgentMoveSkipped bounds the skipped entries a move reports.
const MaxAgentMoveSkipped = 50

// AgentMoveEstimate is what a move would carry and whether it can run.
type AgentMoveEstimate struct {
	AgentID  string `json:"agentId"`
	HostID   string `json:"hostId"`
	HostName string `json:"hostName,omitempty"`
	// Files counts the changed tracked files and the untracked files; Bytes is the size of the code package; Commits counts the commits no remote has.
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
	Commits    int    `json:"commits"`
	Branch     string `json:"branch,omitempty"`
	LimitBytes int64  `json:"limitBytes"`
	LimitFiles int    `json:"limitFiles"`
	// Project is the destination project that has the same remote, empty when the destination lacks one.
	Project  string             `json:"project,omitempty"`
	Blockers []AgentMoveBlocker `json:"blockers,omitempty"`
	Skipped  []AgentMoveSkipped `json:"skipped,omitempty"`
}

// Blocked reports whether the move cannot start; a missing project does not block when addProject clones it.
func (e AgentMoveEstimate) Blocked(addProject bool) bool {
	for _, b := range e.Blockers {
		if b.Code != AgentMoveBlockProjectMissing || !addProject {
			return true
		}
	}
	return false
}

// HasBlocker reports whether the estimate carries a blocker with code.
func (e AgentMoveEstimate) HasBlocker(code string) bool {
	for _, b := range e.Blockers {
		if b.Code == code {
			return true
		}
	}
	return false
}

// AgentMoveSnapshot is one move or copy as the source daemon runs it.
type AgentMoveSnapshot struct {
	ID          string `json:"id"`
	AgentID     string `json:"agentId"`
	AgentTitle  string `json:"agentTitle,omitempty"`
	HostID      string `json:"hostId"`
	HostName    string `json:"hostName,omitempty"`
	Mode        string `json:"mode"`
	Phase       string `json:"phase"`
	SentBytes   int64  `json:"sentBytes"`
	TotalBytes  int64  `json:"totalBytes"`
	BytesPerSec int64  `json:"bytesPerSec"`
	Files       int    `json:"files"`
	Error       string `json:"error,omitempty"`
	// Result is set once the destination imported the agent.
	Result    *AgentImportResult `json:"result,omitempty"`
	StartedAt time.Time          `json:"startedAt"`
	UpdatedAt time.Time          `json:"updatedAt"`
}

// Cancelable reports whether the move can still be canceled: only before the destination starts importing.
func (s AgentMoveSnapshot) Cancelable() bool {
	return s.Phase == AgentMovePreparing || s.Phase == AgentMoveSending
}

// Finished reports whether the move ended, successfully or not.
func (s AgentMoveSnapshot) Finished() bool {
	return s.Phase == AgentMoveDone || s.Phase == AgentMoveFailed || s.Phase == AgentMoveCanceled
}

// AgentMoveCancelRequest cancels a running move by MoveID, or with only AgentID dismisses the move an agent proposed.
type AgentMoveCancelRequest struct {
	MoveID  string `json:"moveId,omitempty"`
	AgentID string `json:"agentId,omitempty"`
}

// AgentMovePart is one uploaded file of a move package, checked on arrival and again on import.
type AgentMovePart struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// AgentMoveGit is the git state a move recreates on the destination.
type AgentMoveGit struct {
	RemoteURL string `json:"remoteUrl"`
	// Branch is the source branch, empty for a detached HEAD.
	Branch     string `json:"branch,omitempty"`
	HeadSHA    string `json:"headSha"`
	BaseBranch string `json:"baseBranch,omitempty"`
	// Subdir is the agent's directory relative to the checkout root.
	Subdir string `json:"subdir,omitempty"`
	// RepoPath is the source checkout's path relative to the source user's home (its base name when outside it); a cloned project mirrors it under the destination home.
	RepoPath string `json:"repoPath,omitempty"`
}

// AgentImportPreflightRequest asks the destination whether it can take a move before anything is sent.
type AgentImportPreflightRequest struct {
	RemoteURL string `json:"remoteUrl"`
	Branch    string `json:"branch,omitempty"`
	Provider  string `json:"provider"`
}

// AgentImportPreflightResponse reports the destination's matching project and the tip of its branch of the same name, which the source checks against its own history.
type AgentImportPreflightResponse struct {
	ProjectID   string `json:"projectId,omitempty"`
	ProjectName string `json:"projectName,omitempty"`
	BranchTip   string `json:"branchTip,omitempty"`
	// BranchCheckedOut means a checkout there has the branch, so the move continues on a new branch from the source HEAD.
	BranchCheckedOut bool               `json:"branchCheckedOut,omitempty"`
	Blockers         []AgentMoveBlocker `json:"blockers,omitempty"`
}

// AgentImportRequest creates the moved agent on the destination from the parts uploaded under CopyID. Importing the same CopyID twice returns the first result.
type AgentImportRequest struct {
	CopyID         string          `json:"copyId"`
	Mode           string          `json:"mode"`
	SourceServerID string          `json:"sourceServerId"`
	SourceHostName string          `json:"sourceHostName,omitempty"`
	Agent          AgentSnapshot   `json:"agent"`
	Git            AgentMoveGit    `json:"git"`
	Parts          []AgentMovePart `json:"parts"`
	AddProject     bool            `json:"addProject,omitempty"`
}

// AgentImportResult is the agent and worktree a move created on the destination.
type AgentImportResult struct {
	CopyID      string             `json:"copyId"`
	ServerID    string             `json:"serverId"`
	AgentID     string             `json:"agentId"`
	WorkspaceID string             `json:"workspaceId"`
	ProjectID   string             `json:"projectId,omitempty"`
	Cwd         string             `json:"cwd"`
	Branch      string             `json:"branch,omitempty"`
	Skipped     []AgentMoveSkipped `json:"skipped,omitempty"`
}

// AgentMoveProposal is a move an agent asked for with the request_agent_move tool; it waits on a confirmation card until the user starts or dismisses it, and sending the agent a message withdraws it.
type AgentMoveProposal struct {
	HostID      string    `json:"hostId"`
	HostName    string    `json:"hostName,omitempty"`
	Mode        string    `json:"mode"`
	Reason      string    `json:"reason,omitempty"`
	RequestedAt time.Time `json:"requestedAt"`
}
