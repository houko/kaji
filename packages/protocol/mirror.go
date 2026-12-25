package protocol

import "time"

// Mirroring a workspace of a connected host into a clean checkout on this host, once or live while its session works (Amp's `amp sync`). The source daemon packs the workspace's code state with the session-move packer (a bundle of the commits the mirror lacks, a binary diff of tracked changes and a tar of untracked files that are not ignored) and pushes workspace.mirror.changed to subscribed hosts when it changes; the target daemon downloads the parts over the host link with the binary file transfer frames and recreates them on a kaji-mirror/<branch> branch of the local checkout, pausing as soon as the user edits that checkout. Local edits never flow back.
const (
	// The source host serves these to the target daemon over the host link.
	MsgWorkspaceMirrorPackageReq      = "workspace.mirror.package.request"
	MsgWorkspaceMirrorPackageResp     = "workspace.mirror.package.response"
	MsgWorkspaceMirrorUnsubscribeReq  = "workspace.mirror.unsubscribe.request"
	MsgWorkspaceMirrorUnsubscribeResp = "workspace.mirror.unsubscribe.response"
	// MsgWorkspaceMirrorChanged tells a subscribed host that a workspace's code state changed (WorkspaceMirrorChangedEvent), at most once per MirrorChangeInterval.
	MsgWorkspaceMirrorChanged = "workspace.mirror.changed"

	// The target daemon serves these to clients.
	MsgMirrorStartReq  = "mirror.start.request"
	MsgMirrorStartResp = "mirror.start.response"
	MsgMirrorPauseReq  = "mirror.pause.request"
	MsgMirrorPauseResp = "mirror.pause.response"
	MsgMirrorStopReq   = "mirror.stop.request"
	MsgMirrorStopResp  = "mirror.stop.response"
	MsgMirrorListReq   = "mirror.list.request"
	MsgMirrorListResp  = "mirror.list.response"
	// MsgMirrorChanged pushes a MirrorSnapshot whenever a mirror's state changes; a stopped mirror arrives once more with MirrorStopped.
	MsgMirrorChanged = "mirror.changed"
)

// MirrorChangeInterval is the minimum time between two workspace.mirror.changed events of one workspace.
const MirrorChangeInterval = 2 * time.Second

// Mirror modes: once applies the workspace a single time, live follows it until stopped.
const (
	MirrorModeOnce = "once"
	MirrorModeLive = "live"
)

// Mirror states.
const (
	MirrorSyncing = "syncing"
	// MirrorLive waits for the next change of a live mirror's source.
	MirrorLive = "live"
	// MirrorApplied is a once mirror that finished; its checkout stays on the mirror branch until it is stopped.
	MirrorApplied = "applied"
	MirrorPaused  = "paused"
	MirrorStopped = "stopped"
)

// Reasons a mirror is paused.
const (
	MirrorPauseUser          = "user"
	MirrorPauseLocalChanges  = "local_changes"
	MirrorPauseSourceOffline = "source_offline"
	MirrorPauseTooLarge      = "too_large"
	MirrorPauseFailed        = "failed"
)

// MirrorBranchPrefix names the local branch a mirror checks out, so the user's own branches are never touched.
const MirrorBranchPrefix = "kaji-mirror/"

// WorkspaceMirrorPackageRequest asks the source host for a workspace's code state, by WorkspaceID or by the SessionID working in it.
type WorkspaceMirrorPackageRequest struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	// SinceFingerprint answers Unchanged without packing when the workspace still has this fingerprint.
	SinceFingerprint string `json:"sinceFingerprint,omitempty"`
	// Have is a commit the mirror already has; the bundle leaves it and its history out.
	Have string `json:"have,omitempty"`
	// Subscribe registers the calling session for workspace.mirror.changed events of the workspace.
	Subscribe bool `json:"subscribe,omitempty"`
	// InfoOnly returns the workspace and its git state without packing anything.
	InfoOnly bool `json:"infoOnly,omitempty"`
}

// WorkspaceMirrorPackage is a workspace's code state, packed under PackageID for download with the file transfer frames (FileBeginMeta.MirrorPackage).
type WorkspaceMirrorPackage struct {
	WorkspaceID    string `json:"workspaceId"`
	WorkspaceTitle string `json:"workspaceTitle,omitempty"`
	// Fingerprint hashes HEAD, the index, the tracked changes and the untracked listing.
	Fingerprint string            `json:"fingerprint,omitempty"`
	Unchanged   bool              `json:"unchanged,omitempty"`
	PackageID   string            `json:"packageId,omitempty"`
	Git         SessionMoveGit    `json:"git"`
	Parts       []SessionMovePart `json:"parts,omitempty"`
	Files       int               `json:"files,omitempty"`
	Bytes       int64             `json:"bytes,omitempty"`
	// Blockers explain why nothing was packed (too large, LFS, conflicts).
	Blockers []SessionMoveBlocker `json:"blockers,omitempty"`
	Skipped  []SessionMoveSkipped `json:"skipped,omitempty"`
}

// WorkspaceMirrorUnsubscribeRequest ends the calling session's subscription to a workspace's changes.
type WorkspaceMirrorUnsubscribeRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// WorkspaceMirrorChangedEvent is the payload of workspace.mirror.changed.
type WorkspaceMirrorChangedEvent struct {
	WorkspaceID string `json:"workspaceId"`
	Fingerprint string `json:"fingerprint"`
}

// MirrorStartRequest mirrors a workspace of a connected host (by WorkspaceID, or the SessionID working in it) into TargetDir on this host. SourceHostID is the connected host's ID, serverId or name and may be empty when exactly one host is online; an empty TargetDir picks the local project with the same remote. DryRun checks everything and returns the mirror it would start without touching the checkout.
type MirrorStartRequest struct {
	SourceHostID string `json:"sourceHostId,omitempty"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	SessionID    string `json:"sessionId,omitempty"`
	TargetDir    string `json:"targetDir,omitempty"`
	Mode         string `json:"mode,omitempty"`
	DryRun       bool   `json:"dryRun,omitempty"`
}

// MirrorPauseRequest pauses a mirror, or resumes it when Paused is false; a resumed mirror stays paused while the checkout has local changes.
type MirrorPauseRequest struct {
	MirrorID string `json:"mirrorId"`
	Paused   bool   `json:"paused"`
}

// MirrorStopRequest stops a mirror; Restore first switches the checkout back to the branch it was on before the mirror started, refusing while it has local changes.
type MirrorStopRequest struct {
	MirrorID string `json:"mirrorId"`
	Restore  bool   `json:"restore,omitempty"`
}

// MirrorSnapshot is one mirror as the target daemon runs it.
type MirrorSnapshot struct {
	ID             string `json:"id"`
	SourceHostID   string `json:"sourceHostId"`
	SourceHostName string `json:"sourceHostName,omitempty"`
	SourceServerID string `json:"sourceServerId,omitempty"`
	WorkspaceID    string `json:"workspaceId"`
	WorkspaceTitle string `json:"workspaceTitle,omitempty"`
	TargetDir      string `json:"targetDir"`
	Mode           string `json:"mode"`
	State          string `json:"state"`
	// PauseReason is set while State is MirrorPaused; Error carries the details of a failure.
	PauseReason string `json:"pauseReason,omitempty"`
	Error       string `json:"error,omitempty"`
	// Branch is the source branch; MirrorBranch is the local branch the checkout follows it on.
	Branch       string `json:"branch,omitempty"`
	MirrorBranch string `json:"mirrorBranch,omitempty"`
	HeadSHA      string `json:"headSha,omitempty"`
	Fingerprint  string `json:"fingerprint,omitempty"`
	// OriginalBranch and OriginalHead are where the checkout was before the mirror started; stopping with restore returns there.
	OriginalBranch string               `json:"originalBranch,omitempty"`
	OriginalHead   string               `json:"originalHead,omitempty"`
	Skipped        []SessionMoveSkipped `json:"skipped,omitempty"`
	CreatedAt      time.Time            `json:"createdAt"`
	AppliedAt      *time.Time           `json:"appliedAt,omitempty"`
	UpdatedAt      time.Time            `json:"updatedAt"`
}
