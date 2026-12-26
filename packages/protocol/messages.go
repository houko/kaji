package protocol

import "encoding/json"

// SessionMessage wraps every RPC request, RPC response, and push event inside Envelope{Type: "session"}.
type SessionMessage struct {
	Type           string          `json:"type"`
	RequestID      string          `json:"requestId,omitempty"`
	SubscriptionID string          `json:"subscriptionId,omitempty"`
	Subscribe      bool            `json:"subscribe,omitempty"`
	Error          string          `json:"error,omitempty"`
	Code           string          `json:"code,omitempty"`
	Data           json.RawMessage `json:"data,omitempty"`
}

// Session RPC and push event message type names (Paseo-compatible + dotted namespaced).
const (
	// Directory & Projects
	MsgProjectListReq     = "project.list.request"
	MsgProjectListResp    = "project.list.response"
	MsgProjectCreateReq   = "project.create.request"
	MsgProjectCreateResp  = "project.create.response"
	MsgProjectRenameReq   = "project.rename.request"
	MsgProjectRenameResp  = "project.rename.response"
	MsgProjectUpdateReq   = "project.update.request"
	MsgProjectUpdateResp  = "project.update.response"
	MsgProjectRemoveReq   = "project.remove.request"
	MsgProjectRemoveResp  = "project.remove.response"
	MsgProjectSuggestReq  = "project.suggestions.request"
	MsgProjectSuggestResp = "project.suggestions.response"
	MsgProjectUpdateEvent = "project_update"

	// Workspaces & Labels
	MsgFetchWorkspacesReq      = "fetch_workspaces_request"
	MsgFetchWorkspacesResp     = "fetch_workspaces_response"
	MsgCreateWorkspaceReq      = "workspace.create.request"
	MsgCreateWorkspaceResp     = "workspace.create.response"
	MsgCreateDemoWorkspaceReq  = "workspace.create_demo.request"
	MsgCreateDemoWorkspaceResp = "workspace.create_demo.response"
	MsgRenameWorkspaceReq      = "workspace.title.set.request"
	MsgRenameWorkspaceResp     = "workspace.title.set.response"
	MsgPinWorkspaceReq         = "workspace.pin.set.request"
	MsgPinWorkspaceResp        = "workspace.pin.set.response"
	MsgArchiveWorkspaceReq     = "workspace.archive.request"
	MsgArchiveWorkspaceResp    = "workspace.archive.response"
	MsgUndoArchiveReq          = "workspace.archive.undo.request"
	MsgUndoArchiveResp         = "workspace.archive.undo.response"
	MsgWorkspaceUpdateEvent    = "workspace_update"
	MsgLabelListReq            = "workspace.label.list.request"
	MsgLabelListResp           = "workspace.label.list.response"
	MsgLabelAssignReq          = "workspace.label.assignment.set.request"
	MsgLabelAssignResp         = "workspace.label.assignment.set.response"
	MsgLabelUpdateReq          = "workspace.label.update.request"
	MsgLabelUpdateResp         = "workspace.label.update.response"
	MsgLabelDeleteReq          = "workspace.label.delete.request"
	MsgLabelDeleteResp         = "workspace.label.delete.response"
	MsgLabelUpdateEvent        = "workspace_label_update"

	// Sessions & Timeline
	MsgFetchSessionsReq          = "fetch_sessions_request"
	MsgFetchSessionsResp         = "fetch_sessions_response"
	MsgFetchSessionReq           = "fetch_session_request"
	MsgFetchSessionResp          = "fetch_session_response"
	MsgCreateSessionReq          = "create_session_request"
	MsgCreateSessionResp         = "create_session_response"
	MsgSendSessionMsgReq         = "send_session_message_request"
	MsgSendSessionMsgResp        = "send_session_message_response"
	MsgAbortSessionReq           = "abort_request"
	MsgAbortSessionResp          = "abort_response"
	MsgUpdateSessionReq          = "update_session_request"
	MsgUpdateSessionResp         = "update_session_response"
	MsgArchiveSessionReq         = "archive_session_request"
	MsgArchiveSessionResp        = "archive_session_response"
	MsgDeleteSessionReq          = "delete_session_request"
	MsgDeleteSessionResp         = "delete_session_response"
	MsgRewindSessionReq          = "session.rewind.request"
	MsgRewindSessionResp         = "session.rewind.response"
	MsgRewindPreviewReq          = "session.rewind.preview.request"
	MsgRewindPreviewResp         = "session.rewind.preview.response"
	MsgForkSessionReq            = "session.fork.request"
	MsgForkSessionResp           = "session.fork.response"
	MsgWaitForFinishReq          = "wait_for_finish_request"
	MsgWaitForFinishResp         = "wait_for_finish_response"
	MsgFetchTimelineReq          = "fetch_session_timeline_request"
	MsgFetchTimelineResp         = "fetch_session_timeline_response"
	MsgPermissionRespReq         = "permission_response_request"
	MsgPermissionRespResp        = "permission_response_response"
	MsgFetchProviderSessionsReq  = "fetch_recent_provider_sessions_request"
	MsgFetchProviderSessionsResp = "fetch_recent_provider_sessions_response"
	MsgImportProviderSessionReq  = "provider_session.import.request"
	MsgImportProviderSessionResp = "provider_session.import.response"
	MsgSessionUpdateEvent        = "session_update"
	MsgSessionStreamEvent        = "session_stream"
	MsgSessionDeletedEvent       = "session_deleted"
	MsgSessionArchivedEvent      = "session_archived"
	MsgPermissionReqEvent        = "session_permission_request"
	MsgPermissionResEvent        = "session_permission_resolved"

	// Providers & Slash Commands
	MsgProvidersListReq  = "provider.list.request"
	MsgProvidersListResp = "provider.list.response"
	MsgListCommandsReq   = "commands.list.request"
	MsgListCommandsResp  = "commands.list.response"

	// Git / Checkout / Forge
	MsgCheckoutStatusReq    = "checkout_status_request"
	MsgCheckoutStatusResp   = "checkout_status_response"
	MsgCheckoutDiffReq      = "checkout_diff_request"
	MsgCheckoutDiffResp     = "checkout_diff_response"
	MsgCheckoutCommitsReq   = "checkout.commits.request"
	MsgCheckoutCommitsResp  = "checkout.commits.response"
	MsgCheckoutBranchesReq  = "checkout.branches.request"
	MsgCheckoutBranchesResp = "checkout.branches.response"
	MsgCheckoutSwitchReq    = "checkout.branch.switch.request"
	MsgCheckoutSwitchResp   = "checkout.branch.switch.response"
	MsgCheckoutStageReq     = "checkout.stage.request"
	MsgCheckoutStageResp    = "checkout.stage.response"
	MsgCheckoutUnstageReq   = "checkout.unstage.request"
	MsgCheckoutUnstageResp  = "checkout.unstage.response"
	MsgCheckoutDiscardReq   = "checkout.discard.request"
	MsgCheckoutDiscardResp  = "checkout.discard.response"
	MsgCheckoutCommitReq    = "checkout.commit.request"
	MsgCheckoutCommitResp   = "checkout.commit.response"
	MsgCheckoutPushReq      = "checkout.push.request"
	MsgCheckoutPushResp     = "checkout.push.response"
	MsgCheckoutPullReq      = "checkout.pull.request"
	MsgCheckoutPullResp     = "checkout.pull.response"
	// MsgCheckoutFetchUpstreamReq brings what the checked-out branch pulls from up to date, unless that was done in the last minutes.
	MsgCheckoutFetchUpstreamReq  = "checkout.fetch_upstream.request"
	MsgCheckoutFetchUpstreamResp = "checkout.fetch_upstream.response"
	MsgCheckoutStashReq          = "checkout.stash.request"
	MsgCheckoutStashResp         = "checkout.stash.response"
	MsgCheckoutPRCreateReq       = "checkout.forge.pr.create.request"
	MsgCheckoutPRCreateResp      = "checkout.forge.pr.create.response"
	MsgCheckoutPRMergeReq        = "checkout.forge.pr.merge.request"
	MsgCheckoutPRMergeResp       = "checkout.forge.pr.merge.response"
	MsgCheckoutStatusEvent       = "checkout_status_update"

	// Files
	MsgFileListReq    = "file.list.request"
	MsgFileListResp   = "file.list.response"
	MsgFileReadReq    = "file.read.request"
	MsgFileReadResp   = "file.read.response"
	MsgFileWriteReq   = "file.write.request"
	MsgFileWriteResp  = "file.write.response"
	MsgFileDeleteReq  = "file.delete.request"
	MsgFileDeleteResp = "file.delete.response"
	MsgFileRenameReq  = "file.rename.request"
	MsgFileRenameResp = "file.rename.response"
	MsgDirSuggestReq  = "directory_suggestions_request"
	MsgDirSuggestResp = "directory_suggestions_response"

	// file.restore takes an entry back out of the trash; ServerFeatures.Trash advertises it.
	MsgFileRestoreReq  = "file.restore.request"
	MsgFileRestoreResp = "file.restore.response"

	// Terminals
	MsgTerminalListReq     = "terminal.list.request"
	MsgTerminalListResp    = "terminal.list.response"
	MsgTerminalCreateReq   = "terminal.create.request"
	MsgTerminalCreateResp  = "terminal.create.response"
	MsgTerminalAttachReq   = "terminal.attach.request"
	MsgTerminalAttachResp  = "terminal.attach.response"
	MsgTerminalKillReq     = "terminal.kill.request"
	MsgTerminalKillResp    = "terminal.kill.response"
	MsgTerminalCaptureReq  = "terminal.capture.request"
	MsgTerminalCaptureResp = "terminal.capture.response"
	MsgTerminalUpdateEvent = "terminal_update"

	// Scripts
	MsgScriptListReq     = "script.list.request"
	MsgScriptListResp    = "script.list.response"
	MsgScriptStartReq    = "script.start.request"
	MsgScriptStartResp   = "script.start.response"
	MsgScriptStopReq     = "script.stop.request"
	MsgScriptStopResp    = "script.stop.response"
	MsgScriptUpdateEvent = "script_status_update"
	// MsgScriptRunningReq lists the scripts that run in every workspace, without their output.
	MsgScriptRunningReq  = "script.running.request"
	MsgScriptRunningResp = "script.running.response"
	// MsgScriptOutputReq reads a script's output from an offset on, to follow it.
	MsgScriptOutputReq  = "script.output.request"
	MsgScriptOutputResp = "script.output.response"

	// Schedules
	MsgScheduleListReq     = "schedule.list.request"
	MsgScheduleListResp    = "schedule.list.response"
	MsgScheduleCreateReq   = "schedule.create.request"
	MsgScheduleCreateResp  = "schedule.create.response"
	MsgScheduleUpdateReq   = "schedule.update.request"
	MsgScheduleUpdateResp  = "schedule.update.response"
	MsgScheduleDeleteReq   = "schedule.delete.request"
	MsgScheduleDeleteResp  = "schedule.delete.response"
	MsgScheduleRunOnceReq  = "schedule.run_once.request"
	MsgScheduleRunOnceResp = "schedule.run_once.response"
	MsgScheduleLogsReq     = "schedule.logs.request"
	MsgScheduleLogsResp    = "schedule.logs.response"
	MsgScheduleUpdateEvent = "schedule_update"

	// Plugins
	MsgPluginListReq     = "plugin.list.request"
	MsgPluginListResp    = "plugin.list.response"
	MsgPluginInstallReq  = "plugin.directory.install.request"
	MsgPluginInstallResp = "plugin.directory.install.response"
	MsgPluginToggleReq   = "plugin.toggle.request"
	MsgPluginToggleResp  = "plugin.toggle.response"
	MsgPluginRemoveReq   = "plugin.remove.request"
	MsgPluginRemoveResp  = "plugin.remove.response"

	// Daemon & Config & Pairing
	MsgDaemonStatusReq     = "daemon.get_status.request"
	MsgDaemonStatusResp    = "daemon.get_status.response"
	MsgDaemonConfigGetReq  = "get_daemon_config_request"
	MsgDaemonConfigGetResp = "get_daemon_config_response"
	MsgDaemonConfigSetReq  = "set_daemon_config_request"
	MsgDaemonConfigSetResp = "set_daemon_config_response"
	MsgDaemonPairingReq    = "daemon.get_pairing_offer.request"
	MsgDaemonPairingResp   = "daemon.get_pairing_offer.response"
	MsgDaemonReloadReq     = "daemon.config.reload.request"
	MsgDaemonReloadResp    = "daemon.config.reload.response"

	// Subscriptions & Errors
	MsgUnsubscribeReq  = "subscription.release.request"
	MsgUnsubscribeResp = "subscription.release.response"
	MsgRPCError        = "rpc_error"
)

// Request / Response payload structs.

type CreateProjectRequest struct {
	Path          string `json:"path"`
	Name          string `json:"name,omitempty"`
	WorktreeSetup string `json:"worktreeSetup,omitempty"`
}

type CreateWorkspaceRequest struct {
	ProjectID string `json:"projectId,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	Title     string `json:"title,omitempty"`
	// TitleSource overrides who Title counts as set by; empty means TitleSourceUser when Title is set and TitleSourceAuto otherwise.
	TitleSource        TitleSource         `json:"titleSource,omitempty"`
	CreateWorktree     bool                `json:"createWorktree,omitempty"`
	BranchName         string              `json:"branchName,omitempty"`
	BaseBranch         string              `json:"baseBranch,omitempty"`
	InitialSession     *SessionConfig      `json:"initialSession,omitempty"`
	InitialAttachments []SessionAttachment `json:"initialAttachments,omitempty"`
	InitialPrompt      string              `json:"initialPrompt,omitempty"`
	IdempotencyKey     string              `json:"idempotencyKey,omitempty"`
	// Subscribe streams workspace.create.update events to the caller while a keyed creation runs.
	Subscribe bool `json:"subscribe,omitempty"`
	// WorktreeAction ("branch-off" | "checkout"), RefName and CheckoutSource select how CreateWorktree builds the worktree: branch off RefName or a PR head, check out an existing branch, or check out a PR.
	WorktreeAction string                       `json:"worktreeAction,omitempty"`
	RefName        string                       `json:"refName,omitempty"`
	CheckoutSource *ChangeRequestCheckoutSource `json:"checkoutSource,omitempty"`
	// PRNumber checks out the head of this pull request into the new worktree (requires CreateWorktree), like a CheckoutSource without a forge.
	PRNumber int `json:"prNumber,omitempty"`
	// WorktreeSlug overrides the managed worktree directory slug (requires CreateWorktree).
	WorktreeSlug string `json:"worktreeSlug,omitempty"`
	// ParentWorkspaceID nests the new workspace under an active workspace of the same project.
	ParentWorkspaceID string `json:"parentWorkspaceId,omitempty"`
	// CallerSessionID names the Kaji session creating this workspace through the CLI; the daemon records it as CreatorSessionID when the session exists.
	CallerSessionID string `json:"callerSessionId,omitempty"`
	// CreatedBy is set by the daemon from the requesting connection or tool, never by the client.
	CreatedBy WorkspaceProvenance `json:"-"`
	// Issue starts the workspace from a forge or tracker issue: the daemon renders the repository's issue prompt (the git-ignored .kaji/issue-prompt override, else worktree.issuePrompt, else the default) into an empty InitialPrompt and derives an empty BranchName and Title from the issue.
	Issue *ForgeIssue `json:"issue,omitempty"`
	// Placement lets the daemon create the workspace on the least loaded host instead of its own; nil creates it here. CreateWorkspaceResponse.Host names the host when it is another one.
	Placement *PlacementRequest `json:"placement,omitempty"`
	// Reservation is the HostReserveResponse.ID this workspace uses up.
	Reservation string `json:"reservation,omitempty"`
}

type CreateWorkspaceResponse struct {
	// Host is the connected host that has the workspace and the session; nil for the daemon that answers.
	Host *PlacedHost `json:"host,omitempty"`
	// PlacedBecause says in one line why placement chose the host over the others; empty when the client chose it.
	PlacedBecause string           `json:"placedBecause,omitempty"`
	Workspace     Workspace        `json:"workspace"`
	Session       *SessionSnapshot `json:"session,omitempty"`
	// Creation is set when the request carried an idempotencyKey.
	Creation *CreationSnapshot `json:"creation,omitempty"`
}

type CreateSessionRequest struct {
	WorkspaceID    string                    `json:"workspaceId,omitempty"`
	Cwd            string                    `json:"cwd,omitempty"`
	Config         SessionConfig             `json:"config"`
	Prompt         string                    `json:"prompt,omitempty"`
	Attachments    []SessionAttachment       `json:"attachments,omitempty"`
	ResumeFrom     *SessionPersistenceHandle `json:"resumeFrom,omitempty"`
	IdempotencyKey string                    `json:"idempotencyKey,omitempty"`
	// SessionID lets the caller choose the new session's ID; the daemon rejects one already in use.
	SessionID string `json:"sessionId,omitempty"`
	// Subscribe streams session.create.update events to the caller while a keyed creation runs.
	Subscribe bool `json:"subscribe,omitempty"`
	// CallerSessionID names the session creating this one; it becomes the parent and lends its workspace when none is given.
	CallerSessionID string `json:"callerSessionId,omitempty"`
	// NotifyOnFinish tells the caller session when the new session finishes, errors, needs permission or is closed.
	NotifyOnFinish bool `json:"notifyOnFinish,omitempty"`
	// TurnStallMinutes overrides the daemon's turn_stall_minutes for the turn Prompt starts; 0 disables the stall watchdog for it.
	TurnStallMinutes *int `json:"turnStallMinutes,omitempty"`
	// Budget limits what the new session may spend; nil gives a session created by another session the daemon's child_session_default_budget.
	Budget *ChildBudget `json:"budget,omitempty"`
}

type SendSessionMessageRequest struct {
	SessionID       string              `json:"sessionId"`
	Text            string              `json:"text"`
	Attachments     []SessionAttachment `json:"attachments,omitempty"`
	ClientMessageID string              `json:"clientMessageId,omitempty"`
	Queue           bool                `json:"queue,omitempty"`
	// SourceSessionID marks the message as sent by another session.
	SourceSessionID string `json:"sourceSessionId,omitempty"`
	// ActiveTurnBehavior is queue, steer or interrupt; empty queues.
	ActiveTurnBehavior string `json:"activeTurnBehavior,omitempty"`
	// NotifyOnFinish tells the source session when the recipient finishes this work.
	NotifyOnFinish bool `json:"notifyOnFinish,omitempty"`
	// TurnStallMinutes overrides the daemon's turn_stall_minutes for the turn this message starts; 0 disables the stall watchdog for it.
	TurnStallMinutes *int `json:"turnStallMinutes,omitempty"`
}

type UpdateSessionRequest struct {
	SessionID      string `json:"sessionId"`
	Title          string `json:"title,omitempty"`
	Provider       string `json:"provider,omitempty"`
	Model          string `json:"model,omitempty"`
	Mode           string `json:"mode,omitempty"`
	ThinkingOption string `json:"thinkingOption,omitempty"`
	// ProviderOptions is a patch merged into the session's provider options; a nil value removes a key.
	ProviderOptions map[string]any `json:"providerOptions,omitempty"`
	// Labels are merged into the session's existing labels; an empty value removes that key.
	Labels map[string]string `json:"labels,omitempty"`
	// ResetTitle clears a title the user set: the session goes back to the title derived from its first prompt, which generation may replace. It wins over Title.
	ResetTitle bool `json:"resetTitle,omitempty"`
}

type PermissionResponseRequest struct {
	SessionID    string             `json:"sessionId"`
	PermissionID string             `json:"permissionId"`
	Decision     PermissionDecision `json:"decision"`
	// Scope is what PermissionAllowAlways covers: PermissionScopeTool, also when empty, or PermissionScopeCommand.
	Scope string `json:"scope,omitempty"`
	// Message is the denial reason relayed to the provider when Decision is deny.
	Message string `json:"message,omitempty"`
	// UpdatedInput replaces the tool input when Decision allows the call.
	UpdatedInput map[string]any `json:"updatedInput,omitempty"`
	// Interrupt stops the session's running turn after a denial.
	Interrupt bool `json:"interrupt,omitempty"`
}

// FetchTimelineRequest reads one bounded page. Without Direction it is the original forward read after AfterSequence; with it, Cursor positions a tail, before or after page (see timeline_sync.go).
type FetchTimelineRequest struct {
	SessionID      string            `json:"sessionId"`
	AfterSequence  int64             `json:"afterSequence,omitempty"`
	Limit          int               `json:"limit,omitempty"`
	IncludeRetired bool              `json:"includeRetired,omitempty"`
	Direction      TimelineDirection `json:"direction,omitempty"`
	Cursor         *TimelineCursor   `json:"cursor,omitempty"`
	// WholeTurns extends tail and before pages back to the start of the oldest turn they touch.
	WholeTurns bool `json:"wholeTurns,omitempty"`
}

type FetchTimelineResponse struct {
	SessionID    string        `json:"sessionId"`
	Epoch        int           `json:"epoch"`
	Rows         []TimelineRow `json:"rows"`
	HasMore      bool          `json:"hasMore"`
	LastSequence int64         `json:"lastSequence"`
	// Paged fetch metadata, set when the request names a Direction.
	Direction TimelineDirection `json:"direction,omitempty"`
	// Reset means the page replaces the client's history: the cursor's epoch was stale, so a tail was served instead.
	Reset       bool            `json:"reset,omitempty"`
	StaleCursor bool            `json:"staleCursor,omitempty"`
	StartCursor *TimelineCursor `json:"startCursor,omitempty"`
	EndCursor   *TimelineCursor `json:"endCursor,omitempty"`
	HasOlder    bool            `json:"hasOlder,omitempty"`
	HasNewer    bool            `json:"hasNewer,omitempty"`
	// RetiredSequences names the rows an after page takes back from a client that missed the event saying so: every one of this epoch, wherever the cursor is.
	RetiredSequences []int64 `json:"retiredSequences,omitempty"`
}

type RewindSessionRequest struct {
	SessionID   string `json:"sessionId"`
	ToSequence  int64  `json:"toSequence"`
	RewindFiles bool   `json:"rewindFiles,omitempty"`
	Mode        string `json:"mode,omitempty"` // "conversation" | "files" | "both"
}

// RewindPreviewRequest asks what rewinding the files of a session to ToSequence would change, without changing them.
type RewindPreviewRequest struct {
	SessionID  string `json:"sessionId"`
	ToSequence int64  `json:"toSequence"`
}

// The reasons why files cannot go back to a point of a conversation.
const (
	// RewindNoCheckpoint means that no file checkpoint holds that point, or that Git no longer has it.
	RewindNoCheckpoint = "no_checkpoint"
	// RewindInsideTurn means that the message was sent into a running turn, and checkpoints are taken when a turn starts.
	RewindInsideTurn = "inside_turn"
)

// RewindPreview says what rewinding the files would do. Unavailable is a Rewind* reason when they cannot go back, and empty when they can. Files is cut to the first RewindPreviewFiles by path, and FileCount counts them all. Kept counts the files created since then, which a rewind leaves in place.
type RewindPreview struct {
	Unavailable string       `json:"unavailable,omitempty"`
	Files       []RewindFile `json:"files,omitempty"`
	FileCount   int          `json:"fileCount,omitempty"`
	Kept        int          `json:"kept,omitempty"`
}

// RewindPreviewFiles is how many files a RewindPreview lists.
const RewindPreviewFiles = 200

// RewindFile is a file that a rewind writes: Additions and Deletions are the lines it brings back and takes away, and Restored means that the file is gone now and comes back. Path is relative to the session's folder.
type RewindFile struct {
	Path      string `json:"path"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
	Restored  bool   `json:"restored,omitempty"`
}

type ForkSessionRequest struct {
	SessionID  string `json:"sessionId"`
	AtSequence int64  `json:"atSequence,omitempty"`
	Title      string `json:"title,omitempty"`
}

type WaitForFinishRequest struct {
	SessionID string `json:"sessionId"`
	TimeoutMs int    `json:"timeoutMs,omitempty"`
	// QueuedMessageID is the message in the session's queue whose sender waits. Once it is withdrawn the wait ends with Withdrawn, because no turn will answer it.
	QueuedMessageID string `json:"queuedMessageId,omitempty"`
}

type WaitForFinishResponse struct {
	Session     SessionSnapshot `json:"session"`
	LastMessage string          `json:"lastMessage,omitempty"`
	TimedOut    bool            `json:"timedOut,omitempty"`
	// Canceled is set when the turn was stopped before it finished; LastMessage is then what it said until then.
	Canceled bool `json:"canceled,omitempty"`
	// Withdrawn is set when the message named by QueuedMessageID was taken out of the queue without being run.
	Withdrawn bool `json:"withdrawn,omitempty"`
}

type CheckoutDiffRequest struct {
	Cwd     string           `json:"cwd"`
	Mode    CheckoutDiffMode `json:"mode"`
	BaseRef string           `json:"baseRef,omitempty"`
	// IgnoreWhitespace drops whitespace-only changes (git diff -w).
	IgnoreWhitespace bool `json:"ignoreWhitespace,omitempty"`
	// FromRef and ToRef select the checkpoints of a DiffModeTurn diff; ToRef empty compares with the working tree.
	FromRef string `json:"fromRef,omitempty"`
	ToRef   string `json:"toRef,omitempty"`
	// Paths narrows the diff to these files, and LoadGenerated loads the contents of files a full diff leaves Deferred (the diff pane's "Load diff"). A renamed file loads as a rename when Paths names its old path too.
	Paths         []string `json:"paths,omitempty"`
	LoadGenerated bool     `json:"loadGenerated,omitempty"`
}

type CheckoutDiffResponse struct {
	Cwd   string             `json:"cwd"`
	Mode  CheckoutDiffMode   `json:"mode"`
	Files []CheckoutDiffFile `json:"files"`
	// Truncated reports that the total diff size cap was reached and later files are Deferred.
	Truncated bool `json:"truncated,omitempty"`
	// Error is a typed failure of the comparison itself, such as CHECKPOINT_MISSING for a turn diff.
	Error *CheckoutError `json:"error,omitempty"`
	// Problem says which part of the request could not be followed: a directory outside git, a base branch that does not exist, which compares with HEAD instead, or paths nothing has. Files still hold what there is to show.
	Problem string `json:"problem,omitempty"`
}

type FileReadResponse struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Language string `json:"language,omitempty"`
	Size     int64  `json:"size"`
	Binary   bool   `json:"binary,omitempty"`
	// Version fields let editors detect on-disk changes and save with optimistic concurrency.
	Revision   string `json:"revision,omitempty"`
	ModifiedAt string `json:"modifiedAt,omitempty"`
	Kind       string `json:"kind,omitempty"` // text | image | binary
	MimeType   string `json:"mimeType,omitempty"`
}

type CreateTerminalRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Cwd         string `json:"cwd,omitempty"`
	Title       string `json:"title,omitempty"`
	ProfileID   string `json:"profileId,omitempty"`
	Rows        int    `json:"rows,omitempty"`
	Cols        int    `json:"cols,omitempty"`
}

type DirectorySuggestion struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	IsDir bool   `json:"isDir"`
	IsGit bool   `json:"isGit,omitempty"`
}

// MarshalSessionPayload serializes v into json.RawMessage.
func MarshalSessionPayload(v any) (json.RawMessage, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}
