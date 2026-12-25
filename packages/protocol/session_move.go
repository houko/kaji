package protocol

import (
	"strings"
	"time"
)

// Continuing an idle session on another connected host, ported from T3 Code's "Continue on another machine" (apps/server/src/peer/handoff) and Cindy's task device migration (packages/device-link/src/taskMigration.ts). The source daemon estimates and packs the session's code state (a git bundle of unpushed commits, a binary diff of tracked changes and a tar of untracked files that are not ignored) with its conversation, streams the parts over the host link with the binary file transfer frames, and asks the destination to import them into a new worktree there. A move leaves the source read-only with a link to the new session; a copy leaves it untouched.
const (
	MsgSessionMoveEstimateReq  = "session.move.estimate.request"
	MsgSessionMoveEstimateResp = "session.move.estimate.response"
	MsgSessionMoveStartReq     = "session.move.start.request"
	MsgSessionMoveStartResp    = "session.move.start.response"
	MsgSessionMoveCancelReq    = "session.move.cancel.request"
	MsgSessionMoveCancelResp   = "session.move.cancel.response"
	MsgSessionMoveListReq      = "session.move.list.request"
	MsgSessionMoveListResp     = "session.move.list.response"
	// MsgSessionMoveProgress pushes a SessionMoveSnapshot whenever a move's phase or sent bytes change.
	MsgSessionMoveProgress = "session.move.progress"

	// The destination host serves these to the source daemon over the host link.
	MsgSessionImportPreflightReq  = "session.import.preflight.request"
	MsgSessionImportPreflightResp = "session.import.preflight.response"
	MsgSessionImportReq           = "session.import.request"
	MsgSessionImportResp          = "session.import.response"
)

// Session move modes: a move marks the source read-only with a link to the new session, a copy leaves it untouched.
const (
	SessionMoveModeMove = "move"
	SessionMoveModeCopy = "copy"
)

const (
	// MaxSessionMoveBytes caps the code a move carries (bundle, diff and untracked files); above it the user is asked to push the branch first, as T3 Code's handoff cap.
	MaxSessionMoveBytes int64 = 50 << 20
	// MaxSessionMoveFiles caps the changed and untracked files a move carries, as Cindy's TASK_MIGRATION_MAX_FILES.
	MaxSessionMoveFiles = 500_000
	// MaxSessionMoveTimelineBytes caps the conversation part of a move.
	MaxSessionMoveTimelineBytes int64 = 64 << 20
)

// Session move phases. A move can be canceled until it starts importing on the destination.
const (
	SessionMovePreparing = "preparing"
	SessionMoveSending   = "sending"
	SessionMoveImporting = "importing"
	SessionMoveDone      = "done"
	SessionMoveFailed    = "failed"
	SessionMoveCanceled  = "canceled"
)

// Reasons a session cannot move. SessionMoveBlockProjectMissing alone is resolved by adding the project on the destination (SessionMoveRequest.AddProject), which clones the repository there.
const (
	SessionMoveBlockBusy            = "busy"
	SessionMoveBlockMoved           = "moved"
	SessionMoveBlockNotRepo         = "not_git_repo"
	SessionMoveBlockNoRemote        = "no_remote"
	SessionMoveBlockLFS             = "lfs"
	SessionMoveBlockSubmodules      = "submodules"
	SessionMoveBlockConflicts       = "conflicts"
	SessionMoveBlockTooLarge        = "too_large"
	SessionMoveBlockTooManyFiles    = "too_many_files"
	SessionMoveBlockHostOffline     = "host_offline"
	SessionMoveBlockProviderMissing = "provider_missing"
	SessionMoveBlockProjectMissing  = "project_missing"
	SessionMoveBlockBranchDiverged  = "branch_diverged"
)

// Parts of a move package, uploaded under the move's ID before the import request.
const (
	SessionMovePartBundle    = "commits.bundle"
	SessionMovePartPatch     = "changes.patch"
	SessionMovePartUntracked = "untracked.tar"
	SessionMovePartTimeline  = "timeline.json"
)

// SessionMovePartNames lists every part name a destination accepts, in upload order.
var SessionMovePartNames = []string{SessionMovePartBundle, SessionMovePartPatch, SessionMovePartUntracked, SessionMovePartTimeline}

// Labels linking a moved session and the session that continues it. Values are "<serverId>/<sessionId>".
const (
	// LabelMovedTo marks a source session that was moved and is read-only; LabelMovedToHost names the destination host for display.
	LabelMovedTo     = "kaji.moved-to"
	LabelMovedToHost = "kaji.moved-to-host"
	// LabelContinuedFrom marks a session imported from another host.
	LabelContinuedFrom = "kaji.continued-from"
)

// SessionMoveLink formats a "<serverId>/<sessionId>" label value.
func SessionMoveLink(serverID, sessionID string) string { return serverID + "/" + sessionID }

// ParseSessionMoveLink splits a "<serverId>/<sessionId>" label value.
func ParseSessionMoveLink(v string) (serverID, sessionID string, ok bool) {
	serverID, sessionID, ok = strings.Cut(v, "/")
	return serverID, sessionID, ok && serverID != "" && sessionID != ""
}

// SessionMovedTo returns where a moved session continues; ok is false for a session that was not moved.
func SessionMovedTo(a SessionSnapshot) (serverID, sessionID, hostName string, ok bool) {
	serverID, sessionID, ok = ParseSessionMoveLink(a.Labels[LabelMovedTo])
	return serverID, sessionID, a.Labels[LabelMovedToHost], ok
}

// SessionMoveRequest estimates or starts moving (or copying) an idle session to a connected host. HostID is the connected host's ID or serverId.
type SessionMoveRequest struct {
	SessionID string `json:"sessionId"`
	HostID    string `json:"hostId"`
	Mode      string `json:"mode,omitempty"`
	// AddProject clones the repository on the destination when no project there has the same remote.
	AddProject bool `json:"addProject,omitempty"`
}

// SessionMoveBlocker is one reason a session cannot move; Detail carries the specifics (the branch, the sizes) in English.
type SessionMoveBlocker struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// SessionMoveSkipped is an untracked entry a move leaves behind.
type SessionMoveSkipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// MaxSessionMoveSkipped bounds the skipped entries a move reports.
const MaxSessionMoveSkipped = 50

// SessionMoveEstimate is what a move would carry and whether it can run.
type SessionMoveEstimate struct {
	SessionID string `json:"sessionId"`
	HostID    string `json:"hostId"`
	HostName  string `json:"hostName,omitempty"`
	// Files counts the changed tracked files and the untracked files; Bytes is the size of the code package; Commits counts the commits no remote has.
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
	Commits    int    `json:"commits"`
	Branch     string `json:"branch,omitempty"`
	LimitBytes int64  `json:"limitBytes"`
	LimitFiles int    `json:"limitFiles"`
	// Project is the destination project that has the same remote, empty when the destination lacks one.
	Project  string               `json:"project,omitempty"`
	Blockers []SessionMoveBlocker `json:"blockers,omitempty"`
	Skipped  []SessionMoveSkipped `json:"skipped,omitempty"`
}

// Blocked reports whether the move cannot start; a missing project does not block when addProject clones it.
func (e SessionMoveEstimate) Blocked(addProject bool) bool {
	for _, b := range e.Blockers {
		if b.Code != SessionMoveBlockProjectMissing || !addProject {
			return true
		}
	}
	return false
}

// HasBlocker reports whether the estimate carries a blocker with code.
func (e SessionMoveEstimate) HasBlocker(code string) bool {
	for _, b := range e.Blockers {
		if b.Code == code {
			return true
		}
	}
	return false
}

// SessionMoveSnapshot is one move or copy as the source daemon runs it.
type SessionMoveSnapshot struct {
	ID           string `json:"id"`
	SessionID    string `json:"sessionId"`
	SessionTitle string `json:"sessionTitle,omitempty"`
	HostID       string `json:"hostId"`
	HostName     string `json:"hostName,omitempty"`
	Mode         string `json:"mode"`
	Phase        string `json:"phase"`
	SentBytes    int64  `json:"sentBytes"`
	TotalBytes   int64  `json:"totalBytes"`
	BytesPerSec  int64  `json:"bytesPerSec"`
	Files        int    `json:"files"`
	Error        string `json:"error,omitempty"`
	// Result is set once the destination imported the session.
	Result    *SessionImportResult `json:"result,omitempty"`
	StartedAt time.Time            `json:"startedAt"`
	UpdatedAt time.Time            `json:"updatedAt"`
}

// Cancelable reports whether the move can still be canceled: only before the destination starts importing.
func (s SessionMoveSnapshot) Cancelable() bool {
	return s.Phase == SessionMovePreparing || s.Phase == SessionMoveSending
}

// Finished reports whether the move ended, successfully or not.
func (s SessionMoveSnapshot) Finished() bool {
	return s.Phase == SessionMoveDone || s.Phase == SessionMoveFailed || s.Phase == SessionMoveCanceled
}

// SessionMoveCancelRequest cancels a running move by MoveID, or with only SessionID dismisses the move a session proposed.
type SessionMoveCancelRequest struct {
	MoveID    string `json:"moveId,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

// SessionMovePart is one uploaded file of a move package, checked on arrival and again on import.
type SessionMovePart struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// SessionMoveGit is the git state a move recreates on the destination.
type SessionMoveGit struct {
	RemoteURL string `json:"remoteUrl"`
	// Branch is the source branch, empty for a detached HEAD.
	Branch     string `json:"branch,omitempty"`
	HeadSHA    string `json:"headSha"`
	BaseBranch string `json:"baseBranch,omitempty"`
	// Subdir is the session's directory relative to the checkout root.
	Subdir string `json:"subdir,omitempty"`
	// RepoPath is the source checkout's path relative to the source user's home (its base name when outside it); a cloned project mirrors it under the destination home.
	RepoPath string `json:"repoPath,omitempty"`
}

// SessionImportPreflightRequest asks the destination whether it can take a move before anything is sent.
type SessionImportPreflightRequest struct {
	RemoteURL string `json:"remoteUrl"`
	Branch    string `json:"branch,omitempty"`
	Provider  string `json:"provider"`
}

// SessionImportPreflightResponse reports the destination's matching project and the tip of its branch of the same name, which the source checks against its own history.
type SessionImportPreflightResponse struct {
	ProjectID   string `json:"projectId,omitempty"`
	ProjectName string `json:"projectName,omitempty"`
	BranchTip   string `json:"branchTip,omitempty"`
	// BranchCheckedOut means a checkout there has the branch, so the move continues on a new branch from the source HEAD.
	BranchCheckedOut bool                 `json:"branchCheckedOut,omitempty"`
	Blockers         []SessionMoveBlocker `json:"blockers,omitempty"`
}

// SessionImportRequest creates the moved session on the destination from the parts uploaded under CopyID. Importing the same CopyID twice returns the first result.
type SessionImportRequest struct {
	CopyID         string            `json:"copyId"`
	Mode           string            `json:"mode"`
	SourceServerID string            `json:"sourceServerId"`
	SourceHostName string            `json:"sourceHostName,omitempty"`
	Session        SessionSnapshot   `json:"session"`
	Git            SessionMoveGit    `json:"git"`
	Parts          []SessionMovePart `json:"parts"`
	AddProject     bool              `json:"addProject,omitempty"`
}

// SessionImportResult is the session and worktree a move created on the destination.
type SessionImportResult struct {
	CopyID      string               `json:"copyId"`
	ServerID    string               `json:"serverId"`
	SessionID   string               `json:"sessionId"`
	WorkspaceID string               `json:"workspaceId"`
	ProjectID   string               `json:"projectId,omitempty"`
	Cwd         string               `json:"cwd"`
	Branch      string               `json:"branch,omitempty"`
	Skipped     []SessionMoveSkipped `json:"skipped,omitempty"`
}

// SessionMoveProposal is a move a session asked for with the request_session_move tool; it waits on a confirmation card until the user starts or dismisses it, and sending the session a message withdraws it.
type SessionMoveProposal struct {
	HostID      string    `json:"hostId"`
	HostName    string    `json:"hostName,omitempty"`
	Mode        string    `json:"mode"`
	Reason      string    `json:"reason,omitempty"`
	RequestedAt time.Time `json:"requestedAt"`
}
