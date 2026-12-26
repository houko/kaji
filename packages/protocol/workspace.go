package protocol

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// WorkspaceKind distinguishes plain directories, local checkouts, and git worktrees.
type WorkspaceKind string

const (
	WorkspaceKindDirectory     WorkspaceKind = "directory"
	WorkspaceKindLocalCheckout WorkspaceKind = "local_checkout"
	WorkspaceKindWorktree      WorkspaceKind = "worktree"
)

// Project represents a registered code project / repository root on a host.
type Project struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Path          string         `json:"path"`
	IsGitRepo     bool           `json:"isGitRepo"`
	DefaultBranch string         `json:"defaultBranch,omitempty"`
	RemoteURL     string         `json:"remoteUrl,omitempty"`
	IconColor     string         `json:"iconColor,omitempty"`
	CustomIcon    string         `json:"customIcon,omitempty"`
	WorktreeSetup string         `json:"worktreeSetup,omitempty"`
	Scripts       []ScriptConfig `json:"scripts,omitempty"`
	Sequence      int64          `json:"sequence"`
	CreatedAt     time.Time      `json:"createdAt"`
	UpdatedAt     time.Time      `json:"updatedAt"`
	// AllowedSetupHashes lists approved fingerprints of repository worktree lifecycle commands (paseo.json / kaji.yaml).
	AllowedSetupHashes []string `json:"allowedSetupHashes,omitempty"`
	// SharedPaths names gitignored directories (node_modules, .venv) linked from the main checkout into every new worktree, on top of the repository's worktree.sharedDirectories.
	SharedPaths []string `json:"sharedPaths,omitempty"`
	// Cleanup overrides the daemon-wide workspace cleanup rules for this project; nil inherits them.
	Cleanup *ProjectWorkspaceCleanup `json:"cleanup,omitempty"`
	// ShipMode is how Ship delivers this project's work when its repository's kaji.yaml declares no ship section; empty means branch_pr. ShipPrompt names the saved prompt a custom mode runs.
	ShipMode   ShipMode `json:"shipMode,omitempty"`
	ShipPrompt string   `json:"shipPrompt,omitempty"`
}

// WorkspaceLabel is a host-local colored tag assigned to workspaces.
type WorkspaceLabel struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Sequence int64  `json:"sequence"`
}

// Workspace is a working directory or git worktree hosting sessions, terminals, and scripts.
// WorkspaceBoardStatus represents Orca-style Kanban board columns projected onto workspace cards.
type WorkspaceBoardStatus string

const (
	BoardTodo       WorkspaceBoardStatus = "todo"
	BoardInProgress WorkspaceBoardStatus = "in_progress"
	BoardInReview   WorkspaceBoardStatus = "in_review"
	BoardDone       WorkspaceBoardStatus = "done"
)

type Workspace struct {
	ID               string               `json:"id"`
	ProjectID        string               `json:"projectId,omitempty"`
	Title            string               `json:"title"`
	TitleSource      TitleSource          `json:"titleSource,omitempty"`
	Cwd              string               `json:"cwd"`
	Kind             WorkspaceKind        `json:"kind"`
	Branch           string               `json:"branch,omitempty"`
	BaseBranch       string               `json:"baseBranch,omitempty"`
	Pinned           bool                 `json:"pinned,omitempty"`
	Archived         bool                 `json:"archived,omitempty"`
	LabelIDs         []string             `json:"labelIds,omitempty"`
	BoardStatus      WorkspaceBoardStatus `json:"boardStatus,omitempty"`
	Env              map[string]string    `json:"env,omitempty"`
	ArenaGroupID     string               `json:"arenaGroupId,omitempty"`
	ArenaPrompt      string               `json:"arenaPrompt,omitempty"`
	CheckoutStatus   *CheckoutStatus      `json:"checkoutStatus,omitempty"`
	ActiveSessionIDs []string             `json:"activeSessionIds,omitempty"`
	Sequence         int64                `json:"sequence"`
	CreatedAt        time.Time            `json:"createdAt"`
	UpdatedAt        time.Time            `json:"updatedAt"`
	ArchivedAt       *time.Time           `json:"archivedAt,omitempty"`
	OriginalWorkDir  string               `json:"originalWorkDir,omitempty"`
	// RepositoryWorktrees are the folders below Cwd, with slashes, that are worktrees of the repositories at the same places in OriginalWorkDir, on Branch: Kaji made Cwd for this workspace out of a folder that holds several repositories.
	RepositoryWorktrees []string `json:"repositoryWorktrees,omitempty"`
	// ArenaStart is the commit the arena lane started from, which tells a lane without a commit of its own from one that is merged already.
	ArenaStart string `json:"arenaStart,omitempty"`
	// ArenaCheck judges an arena lane's work with a command, when the arena has one.
	ArenaCheck *ArenaCheck `json:"arenaCheck,omitempty"`
	// ArchivedSessionIDs records the sessions archived together with the workspace so undo can restore them.
	ArchivedSessionIDs []string `json:"archivedSessionIds,omitempty"`
	// WorktreeRemovalError is why the worktree of this archived workspace is still on disk although it was to be deleted; nil once it is gone or the workspace is restored.
	WorktreeRemovalError *WorktreeRemovalError `json:"worktreeRemovalError,omitempty"`
	// WorktreePort is the stable port exported to worktree lifecycle commands as PASEO_WORKTREE_PORT / KAJI_WORKTREE_PORT.
	WorktreePort int `json:"worktreePort,omitempty"`
	// SetupBlocked is set while the repository's lifecycle commands await approval (see Project.AllowedSetupHashes).
	SetupBlocked bool `json:"setupBlocked,omitempty"`
	// AutoArchivedPRURL remembers the merged PR that auto-archived this workspace, so an unarchived workspace is not archived again for it.
	AutoArchivedPRURL string `json:"autoArchivedPrUrl,omitempty"`
	// UntrustedSource is set for checkouts of a fork's pull request; setup hooks and scripts are blocked until the user trusts the workspace.
	UntrustedSource *UntrustedWorkspaceSource `json:"untrustedSource,omitempty"`
	// SnoozedUntil is when a snoozed workspace returns to the inbox (SnoozeIndefinite for until woken); nil when it is not snoozed.
	SnoozedUntil *time.Time `json:"snoozedUntil,omitempty"`
	// Comment is the workspace's live status note, typically a session's checkpoint ("reproduced the auth failure; testing the credential-chain fix"); CommentUpdatedAt is when it last changed.
	Comment          string     `json:"comment,omitempty"`
	CommentUpdatedAt *time.Time `json:"commentUpdatedAt,omitempty"`
	// ParentWorkspaceID nests this workspace under another workspace of the same project in the sidebar, as worker worktrees under their orchestrator.
	ParentWorkspaceID string `json:"parentWorkspaceId,omitempty"`
	// CreatedBy is the surface that created the workspace (user, cli, mcp_session or other_client), empty for workspaces the daemon created itself and those created before it was recorded; CreatorSessionID is the Kaji session that created it, if any. Read the full provenance through Provenance.
	CreatedBy        WorkspaceProvenance `json:"createdBy,omitempty"`
	CreatorSessionID string              `json:"creatorSessionId,omitempty"`
	// BoardCardID is the board card this workspace was started for; the daemon keeps BoardStatus in step with the card's column.
	BoardCardID string `json:"boardCardId,omitempty"`
	// Muted silences the workspace's notifications while it stays listed (unlike a snooze, which leaves the inbox): no desktop notification, toast or push for finishes and errors, and prompts only while NotificationPreferences.MutedAllowUrgent is on. MutedUntil ends the mute (nil: until unmuted); an ended mute clears itself on the daemon's next check (see IsMuted).
	Muted      bool       `json:"muted,omitempty"`
	MutedUntil *time.Time `json:"mutedUntil,omitempty"`
	// Color tints the workspace's sidebar row and header with a palette token (ColorTokens); empty falls back to the project's IconColor.
	Color string `json:"color,omitempty"`
}

// OwnsWorktree reports whether Kaji made the folder of the workspace for it, as a worktree or as a folder of worktrees, so that it can go when the workspace is archived.
func (w *Workspace) OwnsWorktree() bool {
	return w.Kind == WorkspaceKindWorktree || len(w.RepositoryWorktrees) > 0
}

// CheckoutStatus summarizes git state and forge PR status for a directory.
type CheckoutStatus struct {
	Cwd           string           `json:"cwd"`
	IsGitRepo     bool             `json:"isGitRepo"`
	Dir           string           `json:"dir,omitempty"` // where Cwd is below the repository root, "" at the root itself; diffs and ConflictFiles name files from the root
	Branch        string           `json:"branch,omitempty"`
	BaseBranch    string           `json:"baseBranch,omitempty"`
	Upstream      string           `json:"upstream,omitempty"`
	Ahead         int              `json:"ahead,omitempty"`
	Behind        int              `json:"behind,omitempty"`
	Dirty         bool             `json:"dirty"`
	StagedCount   int              `json:"stagedCount,omitempty"`
	ModifiedCount int              `json:"modifiedCount,omitempty"`
	Untracked     int              `json:"untrackedCount,omitempty"`
	ChangedFiles  int              `json:"changedFiles,omitempty"` // files that are staged, modified, untracked or in conflict, each once; 0 from an older daemon
	Additions     int              `json:"additions,omitempty"`
	Deletions     int              `json:"deletions,omitempty"`
	PullRequest   *PullRequestInfo `json:"pullRequest,omitempty"`
	UpdatedAt     time.Time        `json:"updatedAt"`
	HeadSHA       string           `json:"headSha,omitempty"`
	// HasOrigin reports an origin remote, which a branch without an upstream is pushed to. Only a full status says so, not one of FolderRepositories, and not an older daemon's.
	HasOrigin bool `json:"hasOrigin,omitempty"`
	// Forge describes the forge hosting the origin remote, when one is recognized.
	Forge *ForgeInfo `json:"forge,omitempty"`
	// ConflictFiles are the unmerged paths of a merge, rebase or cherry-pick paused in this checkout, and Operation is that operation ("" when git left no marker, e.g. a conflicted stash pop).
	ConflictFiles []string     `json:"conflictFiles,omitempty"`
	Operation     GitOperation `json:"operation,omitempty"`
}

// CheckoutDiffMode selects what a diff compares against.
type CheckoutDiffMode string

const (
	DiffModeWorkingTree CheckoutDiffMode = "working_tree"
	DiffModeStaged      CheckoutDiffMode = "staged"
	DiffModeBranchBase  CheckoutDiffMode = "branch_base"
)

// CheckoutDiffFile holds old/new contents and unified patch for a single changed file.
type CheckoutDiffFile struct {
	Path      string `json:"path"`
	OldPath   string `json:"oldPath,omitempty"`
	Status    string `json:"status"` // "added" | "modified" | "deleted" | "renamed" | "untracked"
	Staged    bool   `json:"staged"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary,omitempty"`
	// TooLarge reports a file whose contents are over the size cap for one file. It still carries its Patch when that is not.
	TooLarge   bool   `json:"tooLarge,omitempty"`
	OldContent string `json:"oldContent,omitempty"`
	NewContent string `json:"newContent,omitempty"`
	Patch      string `json:"patch,omitempty"`
	// Generated marks a lockfile, generated or vendored file, which the diff pane mutes and lists after the files a reviewer reads; GeneratedReason says which rule matched (GeneratedReason* constants).
	Generated       bool   `json:"generated,omitempty"`
	GeneratedReason string `json:"generatedReason,omitempty"`
	// Deferred reports a file left out of the diff, a generated one because its change is large or any other because the diff reached its total size cap: it carries stats only until a CheckoutDiffRequest with Paths and LoadGenerated asks for it.
	Deferred bool `json:"deferred,omitempty"`
	// OldBlob and NewBlob are git's blob ids of the contents of a Deferred or TooLarge file or a Binary image, empty for a side without the file, so a change shows even when the line counts stay the same. FileBeginMeta.Blob downloads what they name.
	OldBlob string `json:"oldBlob,omitempty"`
	NewBlob string `json:"newBlob,omitempty"`
}

// Why a CheckoutDiffFile is Generated.
const (
	// GeneratedReasonAttributes is linguist-generated in .gitattributes.
	GeneratedReasonAttributes = "gitattributes"
	// GeneratedReasonLockfile is a package manager's lockfile, such as go.sum or package-lock.json.
	GeneratedReasonLockfile = "lockfile"
	// GeneratedReasonPattern is a generated file name such as *.pb.go or *_gen.go, or a build output folder such as dist/.
	GeneratedReasonPattern = "pattern"
	// GeneratedReasonVendored is linguist-vendored in .gitattributes, or a vendor/ or node_modules/ folder.
	GeneratedReasonVendored = "vendored"
	// GeneratedReasonHeader is a "Code generated ... DO NOT EDIT." or "@generated" marker at the top of the file.
	GeneratedReasonHeader = "header"
)

// GitCommit describes a single commit in a repository's history.
type GitCommit struct {
	Hash       string    `json:"hash"`
	ShortHash  string    `json:"shortHash"`
	Parents    []string  `json:"parents,omitempty"`
	Subject    string    `json:"subject"`
	Body       string    `json:"body,omitempty"`
	Author     string    `json:"author"`
	Email      string    `json:"email,omitempty"`
	Refs       []string  `json:"refs,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
	FilesCount int       `json:"filesCount,omitempty"`
	Additions  int       `json:"additions,omitempty"`
	Deletions  int       `json:"deletions,omitempty"`
	// RefList says what each of Refs is. Those are as git log shortens them, which does not tell a local branch feat/x from a remote's.
	RefList []GitRef `json:"refList,omitempty"`
}

// The kinds of a GitRef. GitRefHead is a detached HEAD.
const (
	GitRefBranch = "branch"
	GitRefRemote = "remote"
	GitRefTag    = "tag"
	GitRefHead   = "head"
)

// GitRef is a ref on a commit: its name without refs/heads/ and the like, and what it is.
type GitRef struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Current marks what is checked out.
	Current bool `json:"current,omitempty"`
}

// CICheck describes a CI check run on a pull request.
type CICheck struct {
	Name       string `json:"name"`
	Status     string `json:"status"`     // "queued" | "in_progress" | "completed"
	Conclusion string `json:"conclusion"` // "success" | "failure" | "neutral" | "cancelled" | "skipped" | ""
	URL        string `json:"url,omitempty"`
	// Traits are forge-neutral refinements of Status/Conclusion such as "manual", "action_required", and "warning" (see ForgeCheckTrait*).
	Traits []string `json:"traits,omitempty"`
}

// PullRequestInfo describes the change request (GitHub/Gitea pull request, GitLab merge request) associated with a checkout.
type PullRequestInfo struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	Body       string `json:"body,omitempty"`
	State      string `json:"state"` // "open" | "closed" | "merged" | "draft"
	URL        string `json:"url"`
	Author     string `json:"author,omitempty"`
	HeadBranch string `json:"headBranch,omitempty"`
	BaseBranch string `json:"baseBranch,omitempty"`
	Draft      bool   `json:"draft,omitempty"`
	// Mergeable is false when the change request conflicts with its base and nil while the forge has not computed it yet, so an UNKNOWN state is never shown as a conflict.
	Mergeable *bool `json:"mergeable,omitempty"`
	// MergeStateStatus is GitHub's mergeStateStatus (CLEAN, BEHIND, BLOCKED, DIRTY, ...) or GitLab's detailed_merge_status.
	MergeStateStatus string    `json:"mergeStateStatus,omitempty"`
	AutoMerge        bool      `json:"autoMerge,omitempty"`
	Checks           []CICheck `json:"checks,omitempty"`
	UpdatedAt        time.Time `json:"updatedAt,omitempty"`
	HeadSHA          string    `json:"headSha,omitempty"`
	// Forge is the brand id of the forge that owns the change request ("github", "gitlab", "gitea", "forgejo", "codeberg").
	Forge string `json:"forge,omitempty"`
	// ProjectPath is the owner/name (or GitLab group/subgroup/name) path that owns the change request number.
	ProjectPath string `json:"projectPath,omitempty"`
}

// FileEntry describes a file or directory inside a workspace.
type FileEntry struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"` // relative to workspace root
	IsDir    bool      `json:"isDir"`
	Size     int64     `json:"size,omitempty"`
	GitState string    `json:"gitState,omitempty"` // "M", "A", "D", "?", ""
	ModTime  time.Time `json:"modTime,omitempty"`
}

// TerminalProfile configures shell and environment for spawned terminals.
type TerminalProfile struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Shell   string            `json:"shell,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Default bool              `json:"default,omitempty"`
}

// TerminalInfo describes an active PTY terminal managed by the daemon.
type TerminalInfo struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	Title       string    `json:"title"`
	Cwd         string    `json:"cwd"`
	Shell       string    `json:"shell"`
	Rows        int       `json:"rows"`
	Cols        int       `json:"cols"`
	Slot        uint8     `json:"slot"`
	Active      bool      `json:"active"`
	Busy        bool      `json:"busy,omitempty"`
	ExitCode    *int      `json:"exitCode,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	// Activity is what a session in the terminal reported through its hooks; nil when unknown.
	Activity *TerminalActivity `json:"activity,omitempty"`
	// CommandRunning reports that the shell runs a command (OSC 633 C until D), when its shell integration is loaded.
	CommandRunning bool `json:"commandRunning,omitempty"`
	// ProfileID is the terminal profile the terminal was launched from.
	ProfileID string `json:"profileId,omitempty"`
	// Named reports that Title was given, at the start or by a rename: the program's titles no longer apply.
	Named bool `json:"named,omitempty"`
}

// ScriptConfig defines a workspace setup or service script (from kaji.yaml / paseo.json).
type ScriptConfig struct {
	ID      string            `json:"id" yaml:"id"`
	Name    string            `json:"name" yaml:"name"`
	Command string            `json:"command" yaml:"command"`
	Cwd     string            `json:"cwd,omitempty" yaml:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty" yaml:"env,omitempty"`
	// AutoStart is not supported yet: Kaji starts a script only when a user or a session asks for it.
	AutoStart   bool   `json:"autoStart,omitempty" yaml:"autoStart,omitempty"`
	HealthURL   string `json:"healthUrl,omitempty" yaml:"healthUrl,omitempty"`
	ServicePort int    `json:"servicePort,omitempty" yaml:"servicePort,omitempty"`
	// Type is "service" for long-running servers (planned port, peer service env, health-probed) or "script" (default).
	Type string `json:"type,omitempty" yaml:"type,omitempty"`
}

// ScriptStatus tracks a running workspace script.
type ScriptStatus struct {
	ScriptID    string `json:"scriptId"`
	WorkspaceID string `json:"workspaceId"`
	// Cwd is the directory of a run that belongs to no workspace.
	Cwd        string     `json:"cwd,omitempty"`
	Name       string     `json:"name"`
	Command    string     `json:"command"`
	Running    bool       `json:"running"`
	Healthy    bool       `json:"healthy,omitempty"`
	PID        int        `json:"pid,omitempty"`
	Port       int        `json:"port,omitempty"`
	ExitCode   *int       `json:"exitCode,omitempty"`
	OutputTail string     `json:"outputTail,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	// Health is the TCP probe state of a running service: "pending" | "healthy" | "unhealthy" (empty when not running).
	Health string `json:"health,omitempty"`
	// Service marks a long-running server rather than a script that ends by itself.
	Service bool `json:"service,omitempty"`
}

// ScriptOutputRequest asks for what a script's current or last run wrote from Offset on: 0 at first, then Next of the last answer.
type ScriptOutputRequest struct {
	WorkspaceID string `json:"workspaceId"`
	// Cwd names the directory of a run that belongs to no workspace.
	Cwd      string `json:"cwd,omitempty"`
	ScriptID string `json:"scriptId"`
	Offset   int64  `json:"offset,omitempty"`
}

// ScriptOutputResponse is a piece of a script's output with its secrets masked. The end of a running script's output is held back while it could be the start of a secret.
type ScriptOutputResponse struct {
	// Status is the run's state, without its output. Another StartedAt than before means that Offset belongs to an earlier run.
	Status ScriptStatus `json:"status"`
	Output string       `json:"output,omitempty"`
	// Skipped is how many bytes after Offset are missing, because the daemon keeps only the latest output.
	Skipped int64 `json:"skipped,omitempty"`
	Next    int64 `json:"next"`
}

// mainScriptNames are the scripts that run a project when none is a service and none has run yet, the most telling first.
var mainScriptNames = []string{"run", "dev", "start"}

// MainScript is the one of list that runs the project: its first service, else the script run last, else one named as such. It is false when list has none.
func MainScript(list []ScriptStatus) (ScriptStatus, bool) {
	if i := slices.IndexFunc(list, func(st ScriptStatus) bool { return st.Service }); i >= 0 {
		return list[i], true
	}
	last := -1
	for i, st := range list {
		if st.StartedAt != nil && (last < 0 || st.StartedAt.After(*list[last].StartedAt)) {
			last = i
		}
	}
	if last >= 0 {
		return list[last], true
	}
	for _, name := range mainScriptNames {
		if i := slices.IndexFunc(list, func(st ScriptStatus) bool {
			return strings.EqualFold(st.ScriptID, name) || strings.EqualFold(st.Name, name)
		}); i >= 0 {
			return list[i], true
		}
	}
	return ScriptStatus{}, false
}

// Schedule defines a scheduled coding agent task run on a cron or interval cadence, by webhook or PR triggers, or both.
type Schedule struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Cron        string     `json:"cron"`
	BotID       string     `json:"botId,omitempty"`
	WorkspaceID string     `json:"workspaceId,omitempty"`
	Cwd         string     `json:"cwd"`
	Provider    string     `json:"provider"`
	Model       string     `json:"model,omitempty"`
	Mode        string     `json:"mode,omitempty"`
	Prompt      string     `json:"prompt"`
	Paused      bool       `json:"paused"`
	IsHeartbeat bool       `json:"isHeartbeat,omitempty"`
	LastRunAt   *time.Time `json:"lastRunAt,omitempty"`
	NextRunAt   *time.Time `json:"nextRunAt,omitempty"`
	LastStatus  string     `json:"lastStatus,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	// EveryMs runs the schedule at a fixed interval instead of Cron when > 0.
	EveryMs int64 `json:"everyMs,omitempty"`
	// At runs the schedule once at this time instead of on a cadence. The schedule is completed after that run; giving it another time arms it again.
	At *time.Time `json:"at,omitempty"`
	// TimeLimitMinutes stops a run that takes longer, also one that waits for an answer; 0 is no limit.
	TimeLimitMinutes int `json:"timeLimitMinutes,omitempty"`
	// Timezone is the IANA zone Cron is evaluated in (empty means the daemon's local zone).
	Timezone string `json:"timezone,omitempty"`
	// TargetSessionID makes each run prompt this existing session instead of creating a new one (heartbeat).
	TargetSessionID string `json:"targetSessionId,omitempty"`
	ThinkingOption  string `json:"thinkingOption,omitempty"`
	// ProfileID is the session profile each new session starts from, as it is at the time of the run: its instructions and MCP servers, and its provider, model, mode and thinking level where the schedule leaves them empty. It needs a daemon with ServerFeatures.ScheduleProfile.
	ProfileID string `json:"profileId,omitempty"`
	// Isolation controls where new-session runs execute: "" reuses WorkspaceID/Cwd, "local" or "worktree" create a workspace per run.
	Isolation string `json:"isolation,omitempty"`
	// ArchiveOnFinish archives each run's session (and its per-run workspace) when the run ends.
	ArchiveOnFinish bool       `json:"archiveOnFinish,omitempty"`
	MaxRuns         int        `json:"maxRuns,omitempty"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty"`
	RunCount        int        `json:"runCount,omitempty"`
	// Until is a condition in the user's words: every run's session checks it, and the schedule completes after the run that reports it holds. It needs a daemon with ServerFeatures.Loops.
	Until string `json:"until,omitempty"`
	// Completed is terminal: set when MaxRuns or ExpiresAt is reached, Until holds or the target session is gone.
	Completed bool `json:"completed,omitempty"`
	// PreRun is a gate command run before each run's session starts: exit 0 runs the round, exit 2 skips it, and any other outcome fails it closed.
	PreRun *ScheduleHook `json:"preRun,omitempty"`
	// Silent keeps successful runs from notifying: the session calls the schedule_notify tool when the user must look, and errors, permissions and questions still notify. Quiet rounds of new-session schedules are archived.
	Silent bool `json:"silent,omitempty"`
	// Deferred is set while due runs keep being deferred because the target session is busy; it is daemon-owned and cleared when a run reaches the session.
	Deferred *ScheduleDeferral `json:"deferred,omitempty"`
	// Webhook starts a run on each verified webhook delivery that passes its event filters.
	Webhook *ScheduleWebhookTrigger `json:"webhook,omitempty"`
	// PRTrigger starts a run when a pull or merge request changes in the chosen way.
	PRTrigger *SchedulePRTrigger `json:"prTrigger,omitempty"`
}

// ScheduleRun records one execution of a scheduled session.
type ScheduleRun struct {
	ID         string     `json:"id"`
	ScheduleID string     `json:"scheduleId"`
	SessionID  string     `json:"sessionId,omitempty"`
	Status     string     `json:"status"` // "running" | "completed" | "failed" | "skipped" | "interrupted"
	Summary    string     `json:"summary,omitempty"`
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`

	// Per-run workspace for isolated schedules, and whether the run was triggered manually.
	WorkspaceID string `json:"workspaceId,omitempty"`
	Manual      bool   `json:"manual,omitempty"`

	// Hook is the pre-run gate outcome when the schedule has one.
	Hook *ScheduleHookResult `json:"hook,omitempty"`
	// Silent marks a run dispatched as a silent round; Notified marks a run that alerted the user (schedule_notify, or a failed gate that escalated).
	Silent   bool `json:"silent,omitempty"`
	Notified bool `json:"notified,omitempty"`
	// Trigger is the event that started the run, when a webhook or PR trigger did.
	Trigger *ScheduleRunTrigger `json:"trigger,omitempty"`
	// Met reports that the run's session found the schedule's Until condition to hold.
	Met bool `json:"met,omitempty"`
}

// PluginManifest describes an installed Kaji/Paseo plugin.
type PluginManifest struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Description string            `json:"description,omitempty"`
	Author      string            `json:"author,omitempty"`
	Source      string            `json:"source,omitempty"`
	Enabled     bool              `json:"enabled"`
	Path        string            `json:"path,omitempty"`
	Commands    []SlashCommand    `json:"commands,omitempty"`
	Providers   []string          `json:"providers,omitempty"`
	Panels      []PluginPanel     `json:"panels,omitempty" yaml:"panels,omitempty"`
	Themes      []PluginTheme     `json:"themes,omitempty" yaml:"themes,omitempty"`
	Hooks       map[string]string `json:"hooks,omitempty" yaml:"hooks,omitempty"` // hookName -> script path relative to plugin dir
	Metadata    map[string]string `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	// HookPriorities orders the plugin among the participants of each named hook, for its hook scripts and its server process alike: lower runs first, a hook without an entry has DefaultPluginHookPriority, and ties run in plugin-ID order.
	HookPriorities map[string]int `json:"hookPriorities,omitempty" yaml:"hookPriorities,omitempty"`
	// Server declares the long-running plugin process (newline-delimited JSON over stdio, see pkg/daemon/plugins/process.go).
	Server *PluginServerSpec `json:"server,omitempty" yaml:"server,omitempty"`
	// Build lists argv preparation commands run in the plugin directory on git/npm install and update.
	Build [][]string `json:"build,omitempty" yaml:"build,omitempty"`
	// Settings is the schema the app renders as the plugin's settings form.
	Settings []PluginSettingField `json:"settings,omitempty" yaml:"settings,omitempty"`
	// Buttons are declarative actions that invoke a plugin RPC method or slash command.
	Buttons      []PluginButton      `json:"buttons,omitempty" yaml:"buttons,omitempty"`
	Installation *PluginInstallation `json:"installation,omitempty" yaml:"installation,omitempty"`
	// Status and StatusError are runtime-only process state filled on list responses.
	Status      string `json:"status,omitempty" yaml:"-"`
	StatusError string `json:"statusError,omitempty" yaml:"-"`
	// ActiveHooks is runtime-only too: the lifecycle hooks an active plugin answers now, through hook scripts or its server process, in documentation order.
	ActiveHooks []PluginHook `json:"activeHooks,omitempty" yaml:"-"`
}

// SlashCommand represents a built-in, provider, or plugin slash command.
type SlashCommand struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description"`
	Source      string `json:"source" yaml:"source"` // "builtin" | "provider" | "plugin"
	ArgsHint    string `json:"argsHint,omitempty" yaml:"argsHint,omitempty"`
	Exec        string `json:"exec,omitempty" yaml:"exec,omitempty"`         // optional script/binary path inside plugin dir
	Template    string `json:"template,omitempty" yaml:"template,omitempty"` // optional prompt template (supports {{args}})
}

// DefaultSwarmMaxLoad is the DaemonConfig.SwarmMaxLoad of a daemon that sets none.
const DefaultSwarmMaxLoad = 85

// How large a swarm may be. The defaults hold until the user raises them, up to the ceilings; the session that leads a swarm cannot.
const (
	DefaultSwarmMaxTasks   = 32
	MaxSwarmTasks          = 200
	DefaultSwarmMaxWorkers = 8
	MaxSwarmWorkers        = 64
	DefaultSwarmMaxCostUSD = 10
	MaxSwarmMaxCostUSD     = 1000
	DefaultSwarmMaxMinutes = 120
	MaxSwarmMaxMinutes     = 1440
)

// SwarmTaskCap is the most tasks a swarm this daemon leads may have.
func (c DaemonConfig) SwarmTaskCap() int { return cmp.Or(c.SwarmMaxTasks, DefaultSwarmMaxTasks) }

// SwarmWorkerCap is the most workers of a swarm this daemon leads that may run at once.
func (c DaemonConfig) SwarmWorkerCap() int { return cmp.Or(c.SwarmMaxWorkers, DefaultSwarmMaxWorkers) }

// SwarmCostCap is what the workers of a swarm this daemon leads may cost together, in USD.
func (c DaemonConfig) SwarmCostCap() float64 {
	return cmp.Or(c.SwarmMaxCostUSD, DefaultSwarmMaxCostUSD)
}

// SwarmMinuteCap is how many minutes a swarm this daemon leads may work.
func (c DaemonConfig) SwarmMinuteCap() int { return cmp.Or(c.SwarmMaxMinutes, DefaultSwarmMaxMinutes) }

// ValidateSwarmSettings checks the limits of swarms.
func ValidateSwarmSettings(c DaemonConfig) error {
	if c.SwarmMaxLoad < 0 {
		return fmt.Errorf("swarm_max_load must be a percentage above 0, or 0 for the default of %d", DefaultSwarmMaxLoad)
	}
	if n := c.SwarmMaxTasks; n != 0 && (n < 2 || n > MaxSwarmTasks) {
		return fmt.Errorf("swarm_max_tasks must be 2 to %d, or 0 for the default of %d", MaxSwarmTasks, DefaultSwarmMaxTasks)
	}
	if n := c.SwarmMaxWorkers; n < 0 || n > MaxSwarmWorkers {
		return fmt.Errorf("swarm_max_workers must be 1 to %d, or 0 for the default of %d", MaxSwarmWorkers, DefaultSwarmMaxWorkers)
	}
	if v := c.SwarmMaxCostUSD; !(v >= 0 && v <= MaxSwarmMaxCostUSD) {
		return fmt.Errorf("swarm_max_cost_usd must be above 0 and at most %d, or 0 for the default of %d", MaxSwarmMaxCostUSD, DefaultSwarmMaxCostUSD)
	}
	if n := c.SwarmMaxMinutes; n < 0 || n > MaxSwarmMaxMinutes {
		return fmt.Errorf("swarm_max_minutes must be 1 to %d, or 0 for the default of %d", MaxSwarmMaxMinutes, DefaultSwarmMaxMinutes)
	}
	return nil
}

// DaemonConfig holds mutable daemon settings persisted at $KAJI_HOME/config.yaml.
type DaemonConfig struct {
	ListenAddr       string                      `json:"listenAddr" yaml:"listen_addr"`
	RequireProtected bool                        `json:"requireProtectedSecurity" yaml:"require_protected_security"`
	PasswordHash     string                      `json:"-" yaml:"password_hash,omitempty"`
	DefaultProvider  string                      `json:"defaultProvider" yaml:"default_provider"`
	DefaultModel     string                      `json:"defaultModel,omitempty" yaml:"default_model,omitempty"`
	Providers        map[string]ProviderUserConf `json:"providers,omitempty" yaml:"providers,omitempty"`
	TerminalProfiles []TerminalProfile           `json:"terminalProfiles,omitempty" yaml:"terminal_profiles,omitempty"`
	CustomACP        []CustomACPProviderConfig   `json:"customAcp,omitempty" yaml:"custom_acp,omitempty"`
	Speech           SpeechConfig                `json:"speech,omitempty" yaml:"speech,omitempty"`
	ServeWebUI       bool                        `json:"serveWebUi" yaml:"serve_web_ui"`
	InjectKajiTools  bool                        `json:"injectKajiTools" yaml:"inject_kaji_tools"`
	// AutoArchiveMerge is the workspace cleanup merged rule, kept under its original key; read the rule set through WorkspaceCleanupRules.
	AutoArchiveMerge bool `json:"autoArchiveOnMerge" yaml:"auto_archive_on_merge"`
	// WorkspaceCleanup holds the other daemon-wide workspace cleanup rules, run daily and on demand.
	WorkspaceCleanup WorkspaceCleanupConfig `json:"workspaceCleanup" yaml:"workspace_cleanup,omitempty"`
	// ArchiveFinishedAfter is how long a session stays done before the daemon archives it, such as 24h or 3d; empty means DefaultArchiveFinishedAfter and off or 0 never. Read it through ArchiveFinishedDelay.
	ArchiveFinishedAfter string `json:"archiveFinishedAfter" yaml:"archive_finished_after,omitempty"`
	// Hostnames extends the DNS-rebinding Host allowlist beyond the defaults (localhost, *.localhost, IP literals). A leading dot matches a domain and its subdomains; "*" allows any host.
	Hostnames []string `json:"hostnames,omitempty" yaml:"hostnames,omitempty"`
	// CORSAllowedOrigins lists browser origins (or "*") allowed to open WebSockets and call HTTP routes besides same-origin loopback pages.
	CORSAllowedOrigins []string `json:"corsAllowedOrigins,omitempty" yaml:"cors_allowed_origins,omitempty"`
	// DisabledKajiToolGroups switches off Kaji MCP tool groups (orchestration, workspace, schedules, pull_requests, browser, computer, visuals) for every session.
	DisabledKajiToolGroups []string `json:"disabledKajiToolGroups,omitempty" yaml:"disabled_kaji_tool_groups,omitempty"`
	// KajiToolGroupsVersion records which tool group layout DisabledKajiToolGroups was written for (see KajiToolGroupsLayoutVersion); the daemon migrates older layouts once on load and owns this field, so it is not exposed to clients.
	KajiToolGroupsVersion int `json:"-" yaml:"kaji_tool_groups_version,omitempty"`
	// AskParentTimeoutMinutes bounds how long a child session waits for its parent to reply to ask_parent before it is told to continue on its own; 0 waits indefinitely.
	AskParentTimeoutMinutes int `json:"askParentTimeoutMinutes,omitempty" yaml:"ask_parent_timeout_minutes,omitempty"`
	// MetadataGeneration configures LLM-generated titles, branch names, commit messages, and PR text.
	MetadataGeneration MetadataGenerationConfig `json:"metadataGeneration" yaml:"metadata_generation,omitempty"`
	// AutoReview selects the reviewer models of the auto permission mode.
	AutoReview AutoReviewConfig `json:"autoReview" yaml:"auto_review,omitempty"`
	// Review configures the review session: its default provider, model and mode, and whether finished reviews send their findings by themselves. A checkout's kaji.yaml `review` section overrides it.
	Review ReviewConfig `json:"review" yaml:"review,omitempty"`
	// EnableTerminalAgentHooks installs Kaji's activity hooks into Claude Code, Codex and OpenCode configs so sessions in terminals report working, finished and needs-input.
	EnableTerminalAgentHooks bool `json:"enableTerminalAgentHooks" yaml:"enable_terminal_agent_hooks"`
	// PluginsEnabled gates every installed (non-builtin) plugin: processes, hooks and commands.
	PluginsEnabled bool `json:"pluginsEnabled" yaml:"plugins_enabled"`
	// BrowserTools lets sessions drive browser tabs through the browser_* MCP tools; off by default, as Paseo's daemon.tools.groups.browser.
	BrowserTools bool `json:"browserTools" yaml:"browser_tools"`
	// RemoteDesktop lets paired clients with daemon.manage see this machine's screen and drive its pointer and keyboard; off by default.
	RemoteDesktop bool `json:"remoteDesktop" yaml:"remote_desktop"`
	// SessionComputerUse lets sessions on this daemon see the screen and drive the pointer and keyboard through the computer_* MCP tools; off by default, independent of RemoteDesktop.
	SessionComputerUse bool `json:"sessionComputerUse" yaml:"session_computer_use"`
	// HandoffTokenBudget caps the chat history, in estimated tokens, that a provider switch, fork or rewind hands to a new provider session (see EffectiveHandoffTokenBudget).
	HandoffTokenBudget int `json:"handoffTokenBudget,omitempty" yaml:"handoff_token_budget,omitempty"`
	// TurnStallMinutes stops a running turn that has had no progress events for this many minutes (0 disables, at most MaxTurnStallMinutes). Time spent waiting for the user, running background tasks or with the machine asleep does not count.
	TurnStallMinutes int `json:"turnStallMinutes" yaml:"turn_stall_minutes"`
	// TurnRepeatCalls stops a running turn that made one tool call this many times in a row with the same input and the same result (0 disables, else MinTurnRepeatCalls to MaxTurnRepeatCalls). Tools that wait, look for a change or act on a page, a screen or a terminal do not count.
	TurnRepeatCalls int `json:"turnRepeatCalls" yaml:"turn_repeat_calls"`
	// TurnRetries is how often in a row a running turn is tried again after its agent gave up on an overloaded service or a lost connection (0 disables, at most MaxTurnRetries).
	TurnRetries int `json:"turnRetries" yaml:"turn_retries"`
	// BackupModels go on, in this order, with a turn whose own model fails for good, such as with a used-up quota, a refused login or a service that stays down. None by default: a model of another provider gets the conversation's history.
	BackupModels []BackupModel `json:"backupModels" yaml:"backup_models,omitempty"`
	// QuickReplies are the short replies the apps offer to put into the message box; none means the built-in ones in the language of the app.
	QuickReplies []string `json:"quickReplies" yaml:"quick_replies,omitempty"`
	// TurnMaxMinutes stops a running turn after this many minutes (0 disables, at most MaxTurnMaxMinutes); time spent waiting for the user or with the machine asleep does not count. Sessions can override it (SessionLimits).
	TurnMaxMinutes int `json:"turnMaxMinutes,omitempty" yaml:"turn_max_minutes,omitempty"`
	// TurnMaxCostUSD stops a running turn once its reported cost reaches this many USD (0 disables); providers that report no cost are not limited.
	TurnMaxCostUSD float64 `json:"turnMaxCostUsd,omitempty" yaml:"turn_max_cost_usd,omitempty"`
	// SessionMaxCostUSD holds a session's next turn once its lifetime reported cost reaches this many USD (0 disables), until the user raises its cap.
	SessionMaxCostUSD float64 `json:"sessionMaxCostUsd,omitempty" yaml:"session_max_cost_usd,omitempty"`
	// ChildSessionDefaultBudget is the budget of a session another session creates without giving one (all zero: none).
	ChildSessionDefaultBudget ChildBudget `json:"childSessionDefaultBudget" yaml:"child_session_default_budget,omitempty"`
	// ChildSessionModel is what a session runs that another session creates without naming a provider or a model; without a provider it runs what its creator runs.
	ChildSessionModel ChildSessionModel `json:"childSessionModel" yaml:"child_session_model,omitempty"`
	// SwarmMaxLoad is the share of a host's cores, in percent, up to which a swarm this daemon leads starts further workers there; 0 means DefaultSwarmMaxLoad.
	SwarmMaxLoad int `json:"swarmMaxLoad,omitempty" yaml:"swarm_max_load,omitempty"`
	// SwarmMaxTasks is the most tasks of a swarm this daemon leads; 0 means DefaultSwarmMaxTasks. Read it through SwarmTaskCap.
	SwarmMaxTasks int `json:"swarmMaxTasks,omitempty" yaml:"swarm_max_tasks,omitempty"`
	// SwarmMaxWorkers is the most workers of such a swarm that run at once, on all hosts together; 0 means DefaultSwarmMaxWorkers. Read it through SwarmWorkerCap.
	SwarmMaxWorkers int `json:"swarmMaxWorkers,omitempty" yaml:"swarm_max_workers,omitempty"`
	// SwarmMaxCostUSD stops such a swarm once its workers cost this much together; 0 means DefaultSwarmMaxCostUSD. Providers that report no cost are limited by SwarmMaxMinutes only. Read it through SwarmCostCap.
	SwarmMaxCostUSD float64 `json:"swarmMaxCostUsd,omitempty" yaml:"swarm_max_cost_usd,omitempty"`
	// SwarmMaxMinutes stops such a swarm after this many minutes in which a worker was at work; 0 means DefaultSwarmMaxMinutes. Read it through SwarmMinuteCap.
	SwarmMaxMinutes int `json:"swarmMaxMinutes,omitempty" yaml:"swarm_max_minutes,omitempty"`
	// UsageLimitAutoResume continues a session automatically when the account usage limit its turn hit resets; on by default, and each session's banner can cancel or re-arm it.
	UsageLimitAutoResume bool `json:"usageLimitAutoResume" yaml:"usage_limit_auto_resume"`
	// SendFailedChecks starts a session with the checks that failed on a change request it opened or watches; on by default.
	SendFailedChecks bool `json:"sendFailedChecks" yaml:"send_failed_checks"`
	// AutoCompact compacts a session's provider context once a finished turn used its threshold share of the context window; off by default, and each session can override it.
	AutoCompact AutoCompactConfig `json:"autoCompact" yaml:"auto_compact,omitempty"`
	// KeepAwake keeps the daemon's host from idle-sleeping: off, on, or session (only while sessions, schedule runs and workflow runs work; the default). Read it through KeepAwakeMode.
	KeepAwake KeepAwakeMode `json:"keepAwake,omitempty" yaml:"keep_awake,omitempty"`
	// RemoteInstall says where SSH host setup downloads kaji for a remote platform this machine's own binary cannot serve.
	RemoteInstall RemoteInstallConfig `json:"remoteInstall" yaml:"remote_install,omitempty"`
	// HostPressureWarnings samples memory, disk and CPU every 15 seconds and pushes host.pressure when the machine runs short, naming the heaviest sessions; on by default.
	HostPressureWarnings bool `json:"hostPressureWarnings" yaml:"host_pressure_warnings"`
	// Schedules caps concurrent schedule runs and sets their turn stall limit.
	Schedules SchedulesConfig `json:"schedules" yaml:"schedules"`
	// UpdateRestartWindow caps how often the desktop app restarts its daemon to update it.
	UpdateRestartWindow UpdateRestartWindowConfig `json:"updateRestartWindow" yaml:"update_restart_window,omitempty"`
	// AutoUpdate lets a standalone daemon replace itself with newer releases; on by default. The desktop app updates its own daemon.
	AutoUpdate AutoUpdateConfig `json:"autoUpdate" yaml:"auto_update"`
	// Placement caps what automatic placement may start on this machine.
	Placement PlacementConfig `json:"placement" yaml:"placement,omitempty"`
	// Projects says where imported repositories go and how the daemon signs in to GitHub for them.
	Projects ProjectsConfig `json:"projects" yaml:"projects,omitempty"`
	// Proxy is how the daemon and what it starts reach the internet.
	Proxy ProxyConfig `json:"proxy" yaml:"proxy,omitempty"`
	// Worktrees says where new worktrees go.
	Worktrees WorktreesConfig `json:"worktrees" yaml:"worktrees,omitempty"`
	// Bots configures Orca-style persistent AI teammate bots (enabled by default).
	Bots BotsConfig `json:"bots" yaml:"bots,omitempty"`
	// GC says what garbage collection removes and when. It is only set in config.yaml, so that no client can make the daemon delete more.
	GC GCConfig `json:"-" yaml:"gc"`
	// EventWebhook is where the daemon posts what its sessions and its machine do. It is only set in config.yaml: its URL and secret are credentials, so clients neither see nor replace it.
	EventWebhook EventWebhookConfig `json:"-" yaml:"event_webhook,omitempty"`
	// ControlCenter makes the daemon report on its connected hosts too. It is only set in config.yaml, for the same reason.
	ControlCenter ControlCenterConfig `json:"-" yaml:"control_center,omitempty"`
	// PullRequestEvents says which GitHub repositories are watched for the events that EventWebhook and ControlCenter send about pull requests. Like them it is only set in config.yaml.
	PullRequestEvents PullRequestEventsConfig `json:"-" yaml:"pull_request_events,omitempty"`
	// CloudPool is what every cloud node gets, and lets the daemon create nodes by itself within a budget. It is only set in config.yaml: it spends money.
	CloudPool CloudPoolConfig `json:"-" yaml:"cloud_pool,omitempty"`
	// Rollout is where `kaji rollout` puts its builds. It is only set in config.yaml: only the command on this computer reads it.
	Rollout RolloutConfig `json:"-" yaml:"rollout,omitempty"`
	// Cloud holds the defaults, limits and images of the cloud providers, by their ID. It is only set in config.yaml, so that no client can raise a budget; clients see what applies in CloudStatus.
	Cloud map[string]CloudProviderConfig `json:"-" yaml:"cloud,omitempty"`
	// PrivateHosts keeps the connected hosts of this daemon to itself: it neither tells other daemons about them nor learns theirs. It is only set in config.yaml, so that no connected daemon can change it by saving the settings it sees.
	PrivateHosts bool `json:"-" yaml:"private_hosts,omitempty"`
}

// ChildSessionModel is a provider with one of its models and thinking levels, each its own default when empty.
type ChildSessionModel struct {
	Provider       string `json:"provider,omitempty" yaml:"provider,omitempty"`
	Model          string `json:"model,omitempty" yaml:"model,omitempty"`
	ThinkingOption string `json:"thinkingOption,omitempty" yaml:"thinking_option,omitempty"`
}

// RemoteInstallConfig locates kaji release binaries for SSH host setup. Both templates expand {version}, {os} and {arch} (Go GOOS/GOARCH names); the checksum file holds the binary's SHA-256 hex digest, optionally followed by a file name.
type RemoteInstallConfig struct {
	URLTemplate         string `json:"urlTemplate,omitempty" yaml:"url_template,omitempty"`
	ChecksumURLTemplate string `json:"checksumUrlTemplate,omitempty" yaml:"checksum_url_template,omitempty"`
}

// ProviderUserConf stores per-provider overrides. An entry whose key is not a built-in provider id and that sets Extends defines a new provider profile (e.g. a Claude profile with its own ANTHROPIC_BASE_URL).
type ProviderUserConf struct {
	// Enabled is a legacy field that older configs always wrote as false; it is ignored. Use Disabled to hide a provider.
	Enabled       bool     `json:"enabled" yaml:"enabled"`
	BinaryPath    string   `json:"binaryPath,omitempty" yaml:"binary_path,omitempty"`
	DefaultModel  string   `json:"defaultModel,omitempty" yaml:"default_model,omitempty"`
	DefaultModeID string   `json:"defaultModeId,omitempty" yaml:"default_mode_id,omitempty"`
	ShownModels   []string `json:"shownModels,omitempty" yaml:"shown_models,omitempty"`
	// KajiTools limits the Kaji MCP tools injected into this provider's sessions.
	KajiTools *KajiToolsPolicy `json:"kajiTools,omitempty" yaml:"kaji_tools,omitempty"`

	Disabled    bool              `json:"disabled,omitempty" yaml:"disabled,omitempty"`
	Extends     string            `json:"extends,omitempty" yaml:"extends,omitempty"` // built-in provider id or "acp"
	Label       string            `json:"label,omitempty" yaml:"label,omitempty"`
	Description string            `json:"description,omitempty" yaml:"description,omitempty"`
	Command     []string          `json:"command,omitempty" yaml:"command,omitempty"` // full argv replacing the default launch command
	Env         map[string]string `json:"env,omitempty" yaml:"env,omitempty"`
	// HasSecret tells a client, which never gets Env, that one of ProviderSecretEnvs is saved. The daemon ignores it in what it is sent.
	HasSecret        bool                   `json:"hasSecret,omitempty" yaml:"-"`
	Models           []ProviderProfileModel `json:"models,omitempty" yaml:"models,omitempty"`                      // replaces discovered models
	AdditionalModels []ProviderProfileModel `json:"additionalModels,omitempty" yaml:"additional_models,omitempty"` // merged into discovered models by id
	Options          map[string]any         `json:"options,omitempty" yaml:"options,omitempty"`                    // provider option defaults, deep-merged under each session's providerOptions
	DisallowedTools  []string               `json:"disallowedTools,omitempty" yaml:"disallowed_tools,omitempty"`
	Order            int                    `json:"order,omitempty" yaml:"order,omitempty"`
}

// CustomACPProviderConfig lets users register arbitrary ACP-compatible coding agents.
type CustomACPProviderConfig struct {
	ID      string            `json:"id" yaml:"id"`
	Label   string            `json:"label" yaml:"label"`
	Command string            `json:"command" yaml:"command"`
	Args    []string          `json:"args,omitempty" yaml:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty" yaml:"env,omitempty"`
}

// SpeechConfig configures optional STT/TTS endpoints for voice control.
type SpeechConfig struct {
	Enabled     bool   `json:"enabled" yaml:"enabled"`
	STTEndpoint string `json:"sttEndpoint,omitempty" yaml:"stt_endpoint,omitempty"`
	TTSEndpoint string `json:"ttsEndpoint,omitempty" yaml:"tts_endpoint,omitempty"`
	APIKeyEnv   string `json:"apiKeyEnv,omitempty" yaml:"api_key_env,omitempty"`
	Model       string `json:"model,omitempty" yaml:"model,omitempty"`
	Voice       string `json:"voice,omitempty" yaml:"voice,omitempty"`
	Language    string `json:"language,omitempty" yaml:"language,omitempty"`
	// Per-feature overrides (Paseo features.dictation / features.voiceMode).
	Dictation *SpeechFeatureConfig `json:"dictation,omitempty" yaml:"dictation,omitempty"`
	VoiceMode *SpeechFeatureConfig `json:"voiceMode,omitempty" yaml:"voice_mode,omitempty"`
}

// PairingOffer is encoded into QR codes and kaji://pair links to pair a client with a daemon.
type PairingOffer struct {
	Version          int    `json:"v"`
	ServerID         string `json:"serverId"`
	Hostname         string `json:"hostname,omitempty"`
	TailnetURL       string `json:"tailnetUrl,omitempty"`
	DirectURL        string `json:"directUrl,omitempty"`
	DaemonPublicKey  string `json:"publicKey"` // base64 X25519 public key
	RequireProtected bool   `json:"protected,omitempty"`
	AuthToken        string `json:"token,omitempty"`
}
