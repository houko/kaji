//go:build !js

package server

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// cleanupGrace keeps a workspace touched this recently, which may still be in use (Orca WORKSPACE_CLEANUP_RULE_GRACE_MS).
const cleanupGrace = time.Hour

// cleanupInput is everything the cleanup rules read about one workspace, gathered by cleanupEvidence.
type cleanupInput struct {
	ws protocol.Workspace
	// mainCheckout is true when the workspace directory is its project's own checkout.
	mainCheckout    bool
	lastActivity    time.Time
	sessionRunning  bool
	terminalRunning bool
	setupRunning    bool
	// shared is true when another active workspace uses the same directory.
	shared bool
	// scheduleRun is the status of the schedule run that created the workspace, empty when no run did.
	scheduleRun   string
	arenaFinished bool
	// swarmTaken is true when only swarm workers that are done worked here and their lead has the work.
	swarmTaken bool
	git        protocol.WorkspaceCleanupGit
	// unlanded is true when HEAD has commits that its merged pull request does not have and the base branch neither.
	unlanded bool
	// localFiles is nil until the gitignored files were checked.
	localFiles *protocol.AtRiskLocalFiles
	// nested is nil until the worktree was searched for other repositories.
	nested *protocol.NestedRepositories
}

// cleanupMode distinguishes the rule runner from a user who picked workspaces by hand; force is the user's "delete anyway".
type cleanupMode struct {
	manual bool
	force  bool
	// merged is the moment a pull request turned out to be merged: the work that just ended there is what the rule waits for, so it does not count as recent activity.
	merged bool
	// gc is garbage collection: of the rules only the merged one counts, and the worktrees of workspaces that were archived archivedDays ago go as well, 0 for none.
	gc           bool
	archivedDays int
}

type cleanupVerdict struct {
	action   protocol.WorkspaceCleanupAction
	reason   protocol.WorkspaceCleanupReason
	keep     protocol.WorkspaceCleanupKeepCause
	daysLeft int
}

// evaluateCleanup is the one decision every cleanup entry point shares (Orca evaluateWorkspaceCleanup): which rule matches, then the first protection that keeps the workspace. Hand-picked workspaces skip the rule and policy checks, and force lifts only the protections of local work.
func evaluateCleanup(in cleanupInput, rules protocol.WorkspaceCleanupRules, source protocol.WorkspaceCleanupPolicySource, now time.Time, mode cleanupMode) cleanupVerdict {
	if in.ws.Kind != protocol.WorkspaceKindWorktree || in.mainCheckout {
		return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepNotRemovable}
	}
	if !mode.manual {
		switch {
		case source == protocol.CleanupPolicyProjectOff:
			return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepProjectOff}
		case !mode.gc && !rules.AnyEnabled():
			return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepRulesOff}
		case in.ws.Pinned:
			return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepPinned}
		}
	}
	v := matchCleanupRule(in, rules, now)
	if mode.gc {
		v = matchGC(in, rules, mode.archivedDays, now)
	}
	if v.action == protocol.CleanupKeep {
		if !mode.manual {
			return v
		}
		v = cleanupVerdict{action: protocol.CleanupDelete, reason: protocol.CleanupReasonManual}
	}
	keep := func(cause protocol.WorkspaceCleanupKeepCause) cleanupVerdict {
		return cleanupVerdict{action: protocol.CleanupKeep, reason: v.reason, keep: cause}
	}
	recent := !mode.manual && !mode.merged && now.Sub(in.lastActivity) < cleanupGrace
	if recent && v.reason != protocol.CleanupReasonMerged {
		return keep(protocol.KeepRecentlyActive)
	}
	switch {
	case in.sessionRunning:
		return keep(protocol.KeepSessionRunning)
	case in.terminalRunning:
		return keep(protocol.KeepTerminalRunning)
	case in.setupRunning:
		return keep(protocol.KeepSetupRunning)
	case in.scheduleRun == protocol.ScheduleRunRunning:
		return keep(protocol.KeepScheduleRunning)
	case !mode.manual && (in.git.PRState == "open" || in.git.PRState == "draft"):
		return keep(protocol.KeepOpenPR)
	}
	if v.action == protocol.CleanupArchive {
		return v
	}
	if in.shared {
		return keep(protocol.KeepSharedWorktree)
	}
	if mode.force {
		return v
	}
	keepWhen := rules.EffectiveKeepWhen()
	switch {
	case !in.git.Checked:
		return keep(protocol.KeepGitUnknown)
	case in.git.Dirty:
		return keep(protocol.KeepUncommitted)
	case in.nested != nil && in.nested.Risky():
		// The commits of the worktree's own branch stay in the main repository. Those of a repository inside it do not, so no level lets it go.
		return keep(protocol.KeepNestedRepository)
	case keepWhen != protocol.KeepWhenUncommitted && in.git.Unpushed > 0 && v.reason != protocol.CleanupReasonSwarmWorker:
		// A lead often merges its workers before it pushes, so the swarm rule does not wait for the push. It only matches when the lead's branch or the default branch contains these commits, and the deletion keeps the worker's own branch unless git finds it merged, so no commit becomes unreachable.
		return keep(protocol.KeepUnpushed)
	case v.reason == protocol.CleanupReasonMerged && in.unlanded:
		return keep(protocol.KeepUnmerged)
	case keepWhen == protocol.KeepWhenAnyLocalFiles && in.localFiles != nil && in.localFiles.Risky():
		return keep(protocol.KeepLocalFiles)
	case recent:
		// After a merge the work that keeps the worktree is reported, and it matters more than the hour.
		return keep(protocol.KeepRecentlyActive)
	}
	return v
}

// matchCleanupRule returns the first rule that matches, in the order merged, finished schedule run, finished arena lane, finished swarm worker, inactivity; without a match it says why: waiting for the inactivity rule, already archived, or no rule.
func matchCleanupRule(in cleanupInput, rules protocol.WorkspaceCleanupRules, now time.Time) cleanupVerdict {
	del := func(reason protocol.WorkspaceCleanupReason) cleanupVerdict {
		return cleanupVerdict{action: protocol.CleanupDelete, reason: reason}
	}
	switch {
	case rules.Merged && mergedMatches(in):
		return del(protocol.CleanupReasonMerged)
	case rules.FinishedScheduleRuns && in.scheduleRun != "" && in.scheduleRun != protocol.ScheduleRunRunning:
		return del(protocol.CleanupReasonScheduleRun)
	case rules.FinishedArenaLanes && in.arenaFinished:
		return del(protocol.CleanupReasonArenaLane)
	case rules.FinishedSwarmWorkers && in.swarmTaken:
		return del(protocol.CleanupReasonSwarmWorker)
	}
	none := cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepNoRule}
	if rules.Inactive.Days <= 0 {
		return none
	}
	if left := idleDaysLeft(in, rules.Inactive.Days, now); left > 0 {
		return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepWaiting, daysLeft: left}
	}
	action := rules.InactiveAction()
	if action == protocol.CleanupArchive && in.ws.Archived {
		return cleanupVerdict{action: protocol.CleanupKeep, reason: protocol.CleanupReasonInactive, keep: protocol.KeepAlreadyArchived}
	}
	return cleanupVerdict{action: action, reason: protocol.CleanupReasonInactive}
}

// mergedMatches reports whether the pull request of the workspace was merged. A workspace that the user brought back after that stays.
func mergedMatches(in cleanupInput) bool {
	return in.git.PRState == "merged" && (in.ws.Archived || in.ws.AutoArchivedPRURL == "" || in.ws.AutoArchivedPRURL != in.git.PRURL)
}

// matchGC is the rule of garbage collection: the pull request was merged, or the workspace was archived days ago.
func matchGC(in cleanupInput, rules protocol.WorkspaceCleanupRules, days int, now time.Time) cleanupVerdict {
	if rules.Merged && mergedMatches(in) {
		return cleanupVerdict{action: protocol.CleanupDelete, reason: protocol.CleanupReasonMerged}
	}
	if !in.ws.Archived || days == 0 {
		return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepNoRule}
	}
	if left := idleDaysLeft(in, days, now); left > 0 {
		return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepWaiting, daysLeft: left}
	}
	return cleanupVerdict{action: protocol.CleanupDelete, reason: protocol.CleanupReasonArchived}
}

// idleDaysLeft is how many days are left until nothing happened in the workspace for days, 0 when that is so.
func idleDaysLeft(in cleanupInput, days int, now time.Time) int {
	left := time.Duration(days)*24*time.Hour - now.Sub(in.lastActivity)
	if left <= 0 {
		return 0
	}
	return int((left + 24*time.Hour - 1) / (24 * time.Hour))
}
