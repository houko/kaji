package protocol

import (
	"fmt"
	"strings"
	"time"
)

// Workspace cleanup messages: rule-based cleanup preview, run and report, forced deletion of the branches a cleanup kept, and per-worktree disk usage scans (Orca workspace cleanup and space analysis, T3 Code storage cleanup).
const (
	MsgWorkspaceCleanupPreviewReq         = "workspace.cleanup.preview.request"
	MsgWorkspaceCleanupPreviewResp        = "workspace.cleanup.preview.response"
	MsgWorkspaceCleanupRunReq             = "workspace.cleanup.run.request"
	MsgWorkspaceCleanupRunResp            = "workspace.cleanup.run.response"
	MsgWorkspaceCleanupReportReq          = "workspace.cleanup.report.request"
	MsgWorkspaceCleanupReportResp         = "workspace.cleanup.report.response"
	MsgWorkspaceCleanupDeleteBranchesReq  = "workspace.cleanup.delete_branches.request"
	MsgWorkspaceCleanupDeleteBranchesResp = "workspace.cleanup.delete_branches.response"
	MsgWorkspaceSpaceScanReq              = "workspace.space.scan.request"
	MsgWorkspaceSpaceScanResp             = "workspace.space.scan.response"
	// MsgWorkspaceSpaceProgressEvent is sent only to the client that started the scan, once per measured worktree.
	MsgWorkspaceSpaceProgressEvent = "workspace.space.progress"
)

// MaxWorkspaceCleanupDays bounds the inactivity rule (Orca WORKSPACE_CLEANUP_POLICY_MAX_DAYS).
const MaxWorkspaceCleanupDays = 3650

// WorkspaceCleanupAction is what cleanup does with a workspace: keep it, archive it (hide it and stop its sessions, leaving the worktree on disk) or delete it (archive it, remove its worktree and delete its branch when git considers it merged).
type WorkspaceCleanupAction string

const (
	CleanupKeep    WorkspaceCleanupAction = "keep"
	CleanupArchive WorkspaceCleanupAction = "archive"
	CleanupDelete  WorkspaceCleanupAction = "delete"
)

// WorkspaceCleanupKeepWhen is how much local work keeps a worktree from being deleted (T3 Code "Keep worktrees with local changes", Orca keepWhen).
type WorkspaceCleanupKeepWhen string

const (
	// KeepWhenUncommitted keeps worktrees with uncommitted changes; committed work survives on the branch, and gitignored files go with the worktree.
	KeepWhenUncommitted WorkspaceCleanupKeepWhen = "uncommitted"
	// KeepWhenUnpushed also keeps worktrees whose commits no remote has.
	KeepWhenUnpushed WorkspaceCleanupKeepWhen = "unpushed"
	// KeepWhenAnyLocalFiles also keeps worktrees holding gitignored files the main checkout lacks (an edited .env, a local database); the default.
	KeepWhenAnyLocalFiles WorkspaceCleanupKeepWhen = "any_local_files"
)

// WorkspaceCleanupInactiveRule cleans up workspaces with no session or terminal activity for Days days; 0 turns the rule off.
type WorkspaceCleanupInactiveRule struct {
	Days int `json:"days,omitempty" yaml:"days,omitempty"`
	// Action is archive (the default) or delete.
	Action WorkspaceCleanupAction `json:"action,omitempty" yaml:"action,omitempty"`
}

// WorkspaceCleanupConfig is the daemon-wide workspace_cleanup section. The merged rule is not part of it: it stays the older auto_archive_on_merge key (DaemonConfig.AutoArchiveMerge) so existing configs keep working; read the full rule set through DaemonConfig.WorkspaceCleanupRules.
type WorkspaceCleanupConfig struct {
	Inactive WorkspaceCleanupInactiveRule `json:"inactive" yaml:"inactive,omitempty"`
	// FinishedScheduleRuns deletes the worktrees of isolated schedule runs once the run finished.
	FinishedScheduleRuns bool `json:"finishedScheduleRuns" yaml:"finished_schedule_runs,omitempty"`
	// FinishedArenaLanes deletes arena lanes that lost: archived lanes, and lanes of a group whose winner was adopted.
	FinishedArenaLanes bool `json:"finishedArenaLanes" yaml:"finished_arena_lanes,omitempty"`
	// FinishedSwarmWorkers deletes the worktrees of swarm workers that are done once the lead session's branch contains their commits, or the default branch when the lead is gone. A branch that was squash-merged is not provably merged and stays.
	FinishedSwarmWorkers bool `json:"finishedSwarmWorkers" yaml:"finished_swarm_workers,omitempty"`
	// KeepWhen is empty for the default, any_local_files.
	KeepWhen WorkspaceCleanupKeepWhen `json:"keepWhen,omitempty" yaml:"keep_when,omitempty"`
}

// WorkspaceCleanupRules is one complete rule set: the daemon-wide rules or a project's custom ones.
type WorkspaceCleanupRules struct {
	// Merged deletes worktrees whose pull request merged.
	Merged                 bool `json:"merged" yaml:"merged"`
	WorkspaceCleanupConfig `yaml:",inline"`
}

// mergedCleanupVersion is the version of the merged rule's default, on since 1.
const mergedCleanupVersion = 1

// MigrateMergedCleanup switches the merged rule on, once, and reports whether the config changed. Every config was saved with the rule's old default, off, so nothing tells who chose that; switching it off afterwards lasts.
func MigrateMergedCleanup(c *DaemonConfig) bool {
	if c.MergedCleanupVersion >= mergedCleanupVersion {
		return false
	}
	c.AutoArchiveMerge, c.MergedCleanupVersion = true, mergedCleanupVersion
	return true
}

// AnyEnabled reports whether some rule can clean up a workspace.
func (r WorkspaceCleanupRules) AnyEnabled() bool {
	return r.Merged || r.Inactive.Days > 0 || r.FinishedScheduleRuns || r.FinishedArenaLanes || r.FinishedSwarmWorkers
}

// EffectiveKeepWhen resolves an empty or unknown KeepWhen to the safest level.
func (r WorkspaceCleanupRules) EffectiveKeepWhen() WorkspaceCleanupKeepWhen {
	switch r.KeepWhen {
	case KeepWhenUncommitted, KeepWhenUnpushed:
		return r.KeepWhen
	}
	return KeepWhenAnyLocalFiles
}

// InactiveAction resolves the inactivity rule's action, archive unless delete was chosen.
func (r WorkspaceCleanupRules) InactiveAction() WorkspaceCleanupAction {
	if r.Inactive.Action == CleanupDelete {
		return CleanupDelete
	}
	return CleanupArchive
}

// Validate rejects rule values the daemon cannot run with.
func (r WorkspaceCleanupConfig) Validate() error {
	if r.Inactive.Days < 0 || r.Inactive.Days > MaxWorkspaceCleanupDays {
		return fmt.Errorf("workspace cleanup inactive days must be between 0 and %d, got %d", MaxWorkspaceCleanupDays, r.Inactive.Days)
	}
	switch r.Inactive.Action {
	case "", CleanupArchive, CleanupDelete:
	default:
		return fmt.Errorf("workspace cleanup inactive action must be archive or delete, got %q", r.Inactive.Action)
	}
	switch r.KeepWhen {
	case "", KeepWhenUncommitted, KeepWhenUnpushed, KeepWhenAnyLocalFiles:
	default:
		return fmt.Errorf("workspace cleanup keep_when must be uncommitted, unpushed or any_local_files, got %q", r.KeepWhen)
	}
	return nil
}

// WorkspaceCleanupRules returns the daemon-wide rule set.
func (c DaemonConfig) WorkspaceCleanupRules() WorkspaceCleanupRules {
	return WorkspaceCleanupRules{Merged: c.AutoArchiveMerge, WorkspaceCleanupConfig: c.WorkspaceCleanup}
}

// SetWorkspaceCleanupRules stores a daemon-wide rule set, the merged rule under its older auto_archive_on_merge key.
func (c *DaemonConfig) SetWorkspaceCleanupRules(r WorkspaceCleanupRules) {
	c.AutoArchiveMerge = r.Merged
	c.WorkspaceCleanup = r.WorkspaceCleanupConfig
}

// ProjectCleanupMode says whether a project follows the daemon-wide cleanup rules, opts out, or has its own.
type ProjectCleanupMode string

const (
	ProjectCleanupInherit ProjectCleanupMode = "inherit"
	ProjectCleanupOff     ProjectCleanupMode = "off"
	ProjectCleanupCustom  ProjectCleanupMode = "custom"
)

// ProjectWorkspaceCleanup is a project's cleanup override; nil or inherit follows the daemon-wide rules. Custom holds a full rule set, seeded from the daemon-wide rules when chosen.
type ProjectWorkspaceCleanup struct {
	Mode  ProjectCleanupMode     `json:"mode"`
	Rules *WorkspaceCleanupRules `json:"rules,omitempty"`
}

// Validate rejects an override mode or custom rule values the daemon cannot run with; nil is valid and inherits.
func (o *ProjectWorkspaceCleanup) Validate() error {
	if o == nil {
		return nil
	}
	switch o.Mode {
	case "", ProjectCleanupInherit, ProjectCleanupOff, ProjectCleanupCustom:
	default:
		return fmt.Errorf("project cleanup mode must be inherit, off or custom, got %q", o.Mode)
	}
	if o.Rules != nil {
		return o.Rules.Validate()
	}
	return nil
}

// WorkspaceCleanupPolicySource says where a workspace's rules came from.
type WorkspaceCleanupPolicySource string

const (
	CleanupPolicyGlobal        WorkspaceCleanupPolicySource = "global"
	CleanupPolicyProjectOff    WorkspaceCleanupPolicySource = "project_off"
	CleanupPolicyProjectCustom WorkspaceCleanupPolicySource = "project_custom"
)

// ResolveWorkspaceCleanupRules applies a project's override (p may be nil) to the daemon-wide rules.
func ResolveWorkspaceCleanupRules(cfg DaemonConfig, p *Project) (WorkspaceCleanupRules, WorkspaceCleanupPolicySource) {
	if p != nil && p.Cleanup != nil {
		switch p.Cleanup.Mode {
		case ProjectCleanupOff:
			return WorkspaceCleanupRules{}, CleanupPolicyProjectOff
		case ProjectCleanupCustom:
			if p.Cleanup.Rules != nil {
				return *p.Cleanup.Rules, CleanupPolicyProjectCustom
			}
		}
	}
	return cfg.WorkspaceCleanupRules(), CleanupPolicyGlobal
}

// WorkspaceCleanupReason names the rule that matched a workspace.
type WorkspaceCleanupReason string

const (
	CleanupReasonMerged      WorkspaceCleanupReason = "merged"
	CleanupReasonInactive    WorkspaceCleanupReason = "inactive"
	CleanupReasonScheduleRun WorkspaceCleanupReason = "schedule_run"
	CleanupReasonArenaLane   WorkspaceCleanupReason = "arena_lane"
	CleanupReasonSwarmWorker WorkspaceCleanupReason = "swarm_worker"
	// CleanupReasonArchived is a workspace that was archived gc.archived_worktree_days ago (GCConfig).
	CleanupReasonArchived WorkspaceCleanupReason = "archived"
	// CleanupReasonManual is a workspace the user picked by hand.
	CleanupReasonManual WorkspaceCleanupReason = "manual"
)

// WorkspaceCleanupKeepCause says why cleanup leaves a workspace alone: the first that applies (Orca WorkspaceCleanupKeepCause).
type WorkspaceCleanupKeepCause string

const (
	// KeepNotRemovable is a main checkout or plain directory: cleanup only ever removes worktrees.
	KeepNotRemovable    WorkspaceCleanupKeepCause = "not_removable"
	KeepProjectOff      WorkspaceCleanupKeepCause = "project_off"
	KeepRulesOff        WorkspaceCleanupKeepCause = "rules_off"
	KeepPinned          WorkspaceCleanupKeepCause = "pinned"
	KeepNoRule          WorkspaceCleanupKeepCause = "no_rule"
	KeepWaiting         WorkspaceCleanupKeepCause = "waiting"
	KeepRecentlyActive  WorkspaceCleanupKeepCause = "recently_active"
	KeepSessionRunning  WorkspaceCleanupKeepCause = "session_running"
	KeepTerminalRunning WorkspaceCleanupKeepCause = "terminal_running"
	KeepSetupRunning    WorkspaceCleanupKeepCause = "setup_running"
	KeepScheduleRunning WorkspaceCleanupKeepCause = "schedule_running"
	KeepSharedWorktree  WorkspaceCleanupKeepCause = "shared_worktree"
	KeepOpenPR          WorkspaceCleanupKeepCause = "open_pr"
	KeepUncommitted     WorkspaceCleanupKeepCause = "uncommitted"
	KeepUnpushed        WorkspaceCleanupKeepCause = "unpushed"
	// KeepUnmerged is a branch whose work is on a remote but not in its base branch. It keeps a finished session, and the worktree of a merged pull request that has commits from after the merge.
	KeepUnmerged   WorkspaceCleanupKeepCause = "unmerged"
	KeepLocalFiles WorkspaceCleanupKeepCause = "local_files"
	// KeepNestedRepository is a repository in a gitignored folder of the worktree with work that is nowhere else, or that could not be checked. It counts at every KeepWhen level.
	KeepNestedRepository WorkspaceCleanupKeepCause = "nested_repository"
	KeepGitUnknown       WorkspaceCleanupKeepCause = "git_unknown"
	KeepAlreadyArchived  WorkspaceCleanupKeepCause = "already_archived"
	KeepWorkspaceMissing WorkspaceCleanupKeepCause = "workspace_missing"
)

// Text says in plain words why a worktree stays.
func (k WorkspaceCleanupKeepCause) Text() string {
	switch k {
	case KeepUncommitted:
		return "uncommitted changes"
	case KeepUnpushed:
		return "commits that are on no remote"
	case KeepUnmerged:
		return "commits that the merged pull request does not have"
	case KeepLocalFiles:
		return "ignored files that are only there"
	case KeepNestedRepository:
		return "another repository inside it with work of its own"
	case KeepGitUnknown:
		return "git could not read it"
	case KeepRecentlyActive:
		return "used within the last hour"
	case KeepSessionRunning:
		return "a session is at work"
	case KeepTerminalRunning:
		return "a terminal runs a command"
	case KeepSharedWorktree:
		return "another workspace uses it"
	}
	return strings.ReplaceAll(string(k), "_", " ")
}

// Passing reports whether the cause goes away by itself, so that nobody has to do anything about it.
func (k WorkspaceCleanupKeepCause) Passing() bool {
	switch k {
	case KeepWaiting, KeepRecentlyActive, KeepSessionRunning, KeepTerminalRunning, KeepSetupRunning, KeepScheduleRunning:
		return true
	}
	return false
}

// Forceable reports whether a user may override the cause with "delete anyway": it only guards local work, which the confirmation names.
func (k WorkspaceCleanupKeepCause) Forceable() bool {
	switch k {
	case KeepUncommitted, KeepUnpushed, KeepLocalFiles, KeepNestedRepository, KeepGitUnknown:
		return true
	}
	return false
}

// WorkspaceCleanupGit is the git and pull request evidence of a worktree workspace.
type WorkspaceCleanupGit struct {
	// Checked is false when git could not be read; cleanup then never deletes the worktree.
	Checked   bool `json:"checked"`
	Dirty     bool `json:"dirty,omitempty"`
	Additions int  `json:"additions,omitempty"`
	Deletions int  `json:"deletions,omitempty"`
	// Unpushed counts commits that neither a remote nor the base branch has.
	Unpushed int `json:"unpushed,omitempty"`
	// UpstreamGone is true when the branch tracks a remote branch that no longer exists (typically deleted after its merge).
	UpstreamGone bool   `json:"upstreamGone,omitempty"`
	PRState      string `json:"prState,omitempty"`
	PRNumber     int    `json:"prNumber,omitempty"`
	PRURL        string `json:"prUrl,omitempty"`
}

// WorkspaceCleanupCandidate is one worktree workspace with the evidence cleanup read and its verdict.
type WorkspaceCleanupCandidate struct {
	WorkspaceID    string              `json:"workspaceId"`
	ProjectID      string              `json:"projectId,omitempty"`
	ProjectName    string              `json:"projectName,omitempty"`
	Title          string              `json:"title"`
	Branch         string              `json:"branch,omitempty"`
	Path           string              `json:"path"`
	Archived       bool                `json:"archived,omitempty"`
	LastActivityAt time.Time           `json:"lastActivityAt"`
	Git            WorkspaceCleanupGit `json:"git"`
	LocalFiles     *AtRiskLocalFiles   `json:"localFiles,omitempty"`
	// NestedRepositories is set once a rule or the user would delete the worktree.
	NestedRepositories *NestedRepositories    `json:"nestedRepositories,omitempty"`
	Action             WorkspaceCleanupAction `json:"action"`
	// Reason is the rule that matched, also when a protection keeps the workspace.
	Reason WorkspaceCleanupReason    `json:"reason,omitempty"`
	Keep   WorkspaceCleanupKeepCause `json:"keep,omitempty"`
	// DaysLeft is set when Keep is waiting: days until the inactivity rule fires.
	DaysLeft int `json:"daysLeft,omitempty"`
	// SizeBytes and ReclaimableBytes come from the latest disk usage scan of the worktree; SizeKnown is false when it was never measured.
	SizeKnown        bool  `json:"sizeKnown,omitempty"`
	SizeBytes        int64 `json:"sizeBytes,omitempty"`
	ReclaimableBytes int64 `json:"reclaimableBytes,omitempty"`
}

// WorkspaceCleanupPreviewRequest optionally limits a preview to one project.
type WorkspaceCleanupPreviewRequest struct {
	ProjectID string `json:"projectId,omitempty"`
}

// WorkspaceCleanupPreview is what a cleanup run would do now, without doing it.
type WorkspaceCleanupPreview struct {
	EvaluatedAt time.Time                   `json:"evaluatedAt"`
	Candidates  []WorkspaceCleanupCandidate `json:"candidates"`
}

// WorkspaceCleanupRunRequest runs the rules over every workspace, or cleans up the listed workspaces. Force applies only to listed workspaces and deletes them despite uncommitted, unpushed or local-only work; running sessions, terminals and setup still keep them.
type WorkspaceCleanupRunRequest struct {
	WorkspaceIDs []string `json:"workspaceIds,omitempty"`
	Force        bool     `json:"force,omitempty"`
}

// WorkspaceCleanupOutcome is what a run did with one workspace.
type WorkspaceCleanupOutcome string

const (
	CleanupRemoved  WorkspaceCleanupOutcome = "removed"
	CleanupArchived WorkspaceCleanupOutcome = "archived"
	CleanupKept     WorkspaceCleanupOutcome = "kept"
	CleanupFailed   WorkspaceCleanupOutcome = "failed"
)

// WorkspaceCleanupRunRow is one workspace of a run.
type WorkspaceCleanupRunRow struct {
	WorkspaceID string                    `json:"workspaceId"`
	ProjectID   string                    `json:"projectId,omitempty"`
	Title       string                    `json:"title"`
	Branch      string                    `json:"branch,omitempty"`
	Path        string                    `json:"path,omitempty"`
	Outcome     WorkspaceCleanupOutcome   `json:"outcome"`
	Reason      WorkspaceCleanupReason    `json:"reason,omitempty"`
	Keep        WorkspaceCleanupKeepCause `json:"keep,omitempty"`
	// DaysLeft is set when Keep is waiting.
	DaysLeft int `json:"daysLeft,omitempty"`
	// BranchKept is the branch git refused to delete with `git branch -d` after the worktree was removed, and BranchError git's reason.
	BranchKept  string `json:"branchKept,omitempty"`
	BranchError string `json:"branchError,omitempty"`
	// BranchCommit is where BranchKept pointed then, so a branch that has moved since is not deleted for it.
	BranchCommit string `json:"branchCommit,omitempty"`
	SizeBytes    int64  `json:"sizeBytes,omitempty"`
	// PullRequest is the URL of the merged pull request, set when Reason is merged.
	PullRequest string `json:"pullRequest,omitempty"`
	Error       string `json:"error,omitempty"`
}

// Workspace cleanup run triggers.
const (
	CleanupTriggerScheduled = "scheduled"
	CleanupTriggerManual    = "manual"
	// CleanupTriggerGC is garbage collection, which removes the worktrees of merged pull requests and of archived workspaces.
	CleanupTriggerGC = "gc"
	// CleanupTriggerMerged is the merge of a pull request.
	CleanupTriggerMerged = "merged"
)

// WorkspaceCleanupRun is the receipt of one cleanup run.
type WorkspaceCleanupRun struct {
	ID         string    `json:"id"`
	Trigger    string    `json:"trigger"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
	Removed    int       `json:"removed"`
	Archived   int       `json:"archived"`
	Kept       int       `json:"kept"`
	Failed     int       `json:"failed"`
	// FreedBytes sums the measured sizes of removed worktrees.
	FreedBytes int64 `json:"freedBytes"`
	// Rows lists removed, archived and failed workspaces first, then kept ones.
	Rows []WorkspaceCleanupRunRow `json:"rows,omitempty"`
}

// KeptBranches returns the rows whose branch git refused to delete.
func (r WorkspaceCleanupRun) KeptBranches() []WorkspaceCleanupRunRow {
	var out []WorkspaceCleanupRunRow
	for _, row := range r.Rows {
		if row.BranchKept != "" {
			out = append(out, row)
		}
	}
	return out
}

// WorkspaceCleanupReport lists the latest runs, newest first.
type WorkspaceCleanupReport struct {
	Runs    []WorkspaceCleanupRun `json:"runs"`
	Running bool                  `json:"running"`
	// NextRunAt is when the daily run is due; nil when no rule is on anywhere.
	NextRunAt *time.Time `json:"nextRunAt,omitempty"`
}

// WorkspaceCleanupBranchRef names a branch a cleanup kept, by the workspace it belonged to.
type WorkspaceCleanupBranchRef struct {
	WorkspaceID string `json:"workspaceId"`
	Branch      string `json:"branch"`
}

// WorkspaceCleanupDeleteBranchesRequest force-deletes branches a cleanup kept because git did not consider them merged.
type WorkspaceCleanupDeleteBranchesRequest struct {
	Branches []WorkspaceCleanupBranchRef `json:"branches"`
}

// WorkspaceCleanupBranchResult is the outcome of deleting one kept branch.
type WorkspaceCleanupBranchResult struct {
	WorkspaceCleanupBranchRef
	Deleted bool   `json:"deleted"`
	Error   string `json:"error,omitempty"`
	// Commit is what the deleted branch pointed at, to get it back by.
	Commit string `json:"commit,omitempty"`
}

// WorkspaceCleanupDeleteBranchesResponse answers workspace.cleanup.delete_branches.
type WorkspaceCleanupDeleteBranchesResponse struct {
	Results []WorkspaceCleanupBranchResult `json:"results"`
}

// WorkspaceSpaceScanRequest measures the worktrees of every workspace, of one project, or the listed workspaces. ScanID tags the progress events.
type WorkspaceSpaceScanRequest struct {
	ScanID       string   `json:"scanId"`
	ProjectID    string   `json:"projectId,omitempty"`
	WorkspaceIDs []string `json:"workspaceIds,omitempty"`
}

// WorkspaceSpaceEntry is one top-level file or directory of a worktree.
type WorkspaceSpaceEntry struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Dir   bool   `json:"dir,omitempty"`
	// Reclaimable marks dependency, build and cache output a fresh checkout regenerates.
	Reclaimable bool `json:"reclaimable,omitempty"`
}

// WorkspaceSpaceUsage is the measured size of one worktree (Orca WorkspaceSpaceWorktree).
type WorkspaceSpaceUsage struct {
	WorkspaceID string `json:"workspaceId"`
	ProjectID   string `json:"projectId,omitempty"`
	Title       string `json:"title"`
	Path        string `json:"path"`
	Archived    bool   `json:"archived,omitempty"`
	TotalBytes  int64  `json:"totalBytes"`
	// ReclaimableBytes sums regenerable directories at any depth (node_modules, target, .venv).
	ReclaimableBytes int64 `json:"reclaimableBytes"`
	// Entries are the largest top-level entries, biggest first.
	Entries []WorkspaceSpaceEntry `json:"entries,omitempty"`
	// Partial is true when the time or entry budget cut the walk short, so the sizes are lower bounds.
	Partial   bool      `json:"partial,omitempty"`
	Error     string    `json:"error,omitempty"`
	ScannedAt time.Time `json:"scannedAt"`
}

// WorkspaceSpaceProgress is the payload of workspace.space.progress.
type WorkspaceSpaceProgress struct {
	ScanID string `json:"scanId"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
	// Usage is the worktree measured last.
	Usage WorkspaceSpaceUsage `json:"usage"`
}

// WorkspaceSpaceScanResult answers workspace.space.scan, largest worktrees first.
type WorkspaceSpaceScanResult struct {
	ScanID           string                `json:"scanId"`
	Workspaces       []WorkspaceSpaceUsage `json:"workspaces"`
	TotalBytes       int64                 `json:"totalBytes"`
	ReclaimableBytes int64                 `json:"reclaimableBytes"`
}

// FormatBytes renders a byte count with binary units, as memory and disk sizes are shown.
func FormatBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	value := float64(n) / float64(div)
	if value >= 100 {
		return fmt.Sprintf("%.0f %cB", value, "KMGTP"[exp])
	}
	return fmt.Sprintf("%.1f %cB", value, "KMGTP"[exp])
}
