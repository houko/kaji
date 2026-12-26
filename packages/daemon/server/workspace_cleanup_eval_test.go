//go:build !js

package server

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestEvaluateCleanupRules(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	daysAgo := func(n float64) time.Time { return now.Add(-time.Duration(n * float64(24*time.Hour))) }
	clean := protocol.WorkspaceCleanupGit{Checked: true}
	merged := protocol.WorkspaceCleanupGit{Checked: true, PRState: "merged", PRNumber: 12}
	base := func(edit func(*cleanupInput)) cleanupInput {
		in := cleanupInput{
			ws:           protocol.Workspace{ID: "ws-1", Kind: protocol.WorkspaceKindWorktree, Branch: "feat/a"},
			lastActivity: daysAgo(10),
			git:          clean,
		}
		if edit != nil {
			edit(&in)
		}
		return in
	}
	all := protocol.WorkspaceCleanupRules{
		Merged: true,
		WorkspaceCleanupConfig: protocol.WorkspaceCleanupConfig{
			Inactive:             protocol.WorkspaceCleanupInactiveRule{Days: 7},
			FinishedScheduleRuns: true,
			FinishedArenaLanes:   true,
			FinishedSwarmWorkers: true,
		},
	}
	withKeep := func(k protocol.WorkspaceCleanupKeepWhen) protocol.WorkspaceCleanupRules {
		r := all
		r.KeepWhen = k
		return r
	}
	deleteInactive := all
	deleteInactive.Inactive.Action = protocol.CleanupDelete
	risky := &protocol.AtRiskLocalFiles{Unsaved: []string{".env"}, Total: 1}

	cases := []struct {
		name     string
		in       cleanupInput
		rules    protocol.WorkspaceCleanupRules
		source   protocol.WorkspaceCleanupPolicySource
		mode     cleanupMode
		action   protocol.WorkspaceCleanupAction
		reason   protocol.WorkspaceCleanupReason
		keep     protocol.WorkspaceCleanupKeepCause
		daysLeft int
	}{
		{name: "main checkout kind", in: base(func(in *cleanupInput) { in.ws.Kind = protocol.WorkspaceKindLocalCheckout }), rules: all, action: protocol.CleanupKeep, keep: protocol.KeepNotRemovable},
		{name: "worktree at the project path", in: base(func(in *cleanupInput) { in.mainCheckout = true; in.git = merged }), rules: all, action: protocol.CleanupKeep, keep: protocol.KeepNotRemovable},
		{name: "project off", in: base(func(in *cleanupInput) { in.git = merged }), rules: all, source: protocol.CleanupPolicyProjectOff, action: protocol.CleanupKeep, keep: protocol.KeepProjectOff},
		{name: "rules off", in: base(func(in *cleanupInput) { in.git = merged }), action: protocol.CleanupKeep, keep: protocol.KeepRulesOff},
		{name: "pinned", in: base(func(in *cleanupInput) { in.ws.Pinned = true; in.git = merged }), rules: all, action: protocol.CleanupKeep, keep: protocol.KeepPinned},
		{name: "merged and clean", in: base(func(in *cleanupInput) { in.git = merged }), rules: all, action: protocol.CleanupDelete, reason: protocol.CleanupReasonMerged},
		{name: "merged but touched within the grace hour", in: base(func(in *cleanupInput) { in.git = merged; in.lastActivity = now.Add(-10 * time.Minute) }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonMerged, keep: protocol.KeepRecentlyActive},
		{name: "merged with a running session", in: base(func(in *cleanupInput) { in.git = merged; in.sessionRunning = true }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonMerged, keep: protocol.KeepSessionRunning},
		{name: "merged with a busy terminal", in: base(func(in *cleanupInput) { in.git = merged; in.terminalRunning = true }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonMerged, keep: protocol.KeepTerminalRunning},
		{name: "merged while setup runs", in: base(func(in *cleanupInput) { in.git = merged; in.setupRunning = true }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonMerged, keep: protocol.KeepSetupRunning},
		{name: "merged with uncommitted changes", in: base(func(in *cleanupInput) { in.git = merged; in.git.Dirty = true }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonMerged, keep: protocol.KeepUncommitted},
		{name: "unpushed commits under the default level", in: base(func(in *cleanupInput) { in.git = merged; in.git.Unpushed = 2 }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonMerged, keep: protocol.KeepUnpushed},
		{name: "unpushed commits under keep_when uncommitted", in: base(func(in *cleanupInput) { in.git = merged; in.git.Unpushed = 2 }), rules: withKeep(protocol.KeepWhenUncommitted), action: protocol.CleanupDelete, reason: protocol.CleanupReasonMerged},
		{name: "local files under the default level", in: base(func(in *cleanupInput) { in.git = merged; in.localFiles = risky }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonMerged, keep: protocol.KeepLocalFiles},
		{name: "local files under keep_when unpushed", in: base(func(in *cleanupInput) { in.git = merged; in.localFiles = risky }), rules: withKeep(protocol.KeepWhenUnpushed), action: protocol.CleanupDelete, reason: protocol.CleanupReasonMerged},
		{name: "unreadable git state", in: base(func(in *cleanupInput) { in.git = protocol.WorkspaceCleanupGit{PRState: "merged"} }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonMerged, keep: protocol.KeepGitUnknown},
		{name: "directory shared with an active workspace", in: base(func(in *cleanupInput) { in.git = merged; in.shared = true }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonMerged, keep: protocol.KeepSharedWorktree},
		{name: "inactive rule not due yet", in: base(func(in *cleanupInput) { in.lastActivity = daysAgo(4.5) }), rules: all, action: protocol.CleanupKeep, keep: protocol.KeepWaiting, daysLeft: 3},
		{name: "inactive archives by default", in: base(nil), rules: all, action: protocol.CleanupArchive, reason: protocol.CleanupReasonInactive},
		{name: "inactive archive ignores local work", in: base(func(in *cleanupInput) { in.git.Dirty = true; in.localFiles = risky }), rules: all, action: protocol.CleanupArchive, reason: protocol.CleanupReasonInactive},
		{name: "inactive and already archived", in: base(func(in *cleanupInput) { in.ws.Archived = true }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonInactive, keep: protocol.KeepAlreadyArchived},
		{name: "inactive delete of an archived worktree", in: base(func(in *cleanupInput) { in.ws.Archived = true }), rules: deleteInactive, action: protocol.CleanupDelete, reason: protocol.CleanupReasonInactive},
		{name: "inactive with an open pull request", in: base(func(in *cleanupInput) { in.git.PRState = "open" }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonInactive, keep: protocol.KeepOpenPR},
		{name: "finished schedule run", in: base(func(in *cleanupInput) { in.scheduleRun = protocol.ScheduleRunCompleted; in.lastActivity = daysAgo(1) }), rules: all, action: protocol.CleanupDelete, reason: protocol.CleanupReasonScheduleRun},
		{name: "schedule run still running", in: base(func(in *cleanupInput) { in.scheduleRun = protocol.ScheduleRunRunning; in.lastActivity = daysAgo(1) }), rules: all, action: protocol.CleanupKeep, keep: protocol.KeepWaiting, daysLeft: 6},
		{name: "finished arena lane", in: base(func(in *cleanupInput) { in.arenaFinished = true; in.lastActivity = daysAgo(1) }), rules: all, action: protocol.CleanupDelete, reason: protocol.CleanupReasonArenaLane},
		{name: "finished swarm worker", in: base(func(in *cleanupInput) { in.swarmTaken = true; in.lastActivity = daysAgo(1) }), rules: all, action: protocol.CleanupDelete, reason: protocol.CleanupReasonSwarmWorker},
		{name: "swarm worker the lead merged but did not push", in: base(func(in *cleanupInput) { in.swarmTaken = true; in.git.Unpushed = 2 }), rules: all, action: protocol.CleanupDelete, reason: protocol.CleanupReasonSwarmWorker},
		{name: "swarm worker without the rule", in: base(func(in *cleanupInput) { in.swarmTaken = true; in.lastActivity = daysAgo(1) }), rules: protocol.WorkspaceCleanupRules{Merged: true}, action: protocol.CleanupKeep, keep: protocol.KeepNoRule},
		{name: "swarm worker without the rule keeps unpushed commits", in: base(func(in *cleanupInput) { in.swarmTaken = true; in.git.Unpushed = 2 }), rules: protocol.WorkspaceCleanupRules{WorkspaceCleanupConfig: protocol.WorkspaceCleanupConfig{Inactive: deleteInactive.Inactive}}, action: protocol.CleanupKeep, reason: protocol.CleanupReasonInactive, keep: protocol.KeepUnpushed},
		{name: "swarm worker within the grace hour", in: base(func(in *cleanupInput) { in.swarmTaken = true; in.lastActivity = now.Add(-10 * time.Minute) }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonSwarmWorker, keep: protocol.KeepRecentlyActive},
		{name: "swarm worker with uncommitted changes", in: base(func(in *cleanupInput) { in.swarmTaken = true; in.git.Dirty = true }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonSwarmWorker, keep: protocol.KeepUncommitted},
		{name: "swarm worker with local files", in: base(func(in *cleanupInput) { in.swarmTaken = true; in.localFiles = risky }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonSwarmWorker, keep: protocol.KeepLocalFiles},
		{name: "swarm worker with an open pull request", in: base(func(in *cleanupInput) { in.swarmTaken = true; in.git.PRState = "open" }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonSwarmWorker, keep: protocol.KeepOpenPR},
		{name: "swarm worker sharing its directory", in: base(func(in *cleanupInput) { in.swarmTaken = true; in.shared = true }), rules: all, action: protocol.CleanupKeep, reason: protocol.CleanupReasonSwarmWorker, keep: protocol.KeepSharedWorktree},
		{name: "pinned swarm worker", in: base(func(in *cleanupInput) { in.swarmTaken = true; in.ws.Pinned = true }), rules: all, action: protocol.CleanupKeep, keep: protocol.KeepPinned},
		{name: "no rule matches", in: base(func(in *cleanupInput) { in.lastActivity = daysAgo(1) }), rules: protocol.WorkspaceCleanupRules{Merged: true}, action: protocol.CleanupKeep, keep: protocol.KeepNoRule},
		{name: "merged with commits from after the merge", in: base(func(in *cleanupInput) { in.git.PRState = "merged"; in.unlanded = true }), rules: protocol.WorkspaceCleanupRules{Merged: true}, action: protocol.CleanupKeep, reason: protocol.CleanupReasonMerged, keep: protocol.KeepUnmerged},
		{name: "merged, brought back by the user", in: base(func(in *cleanupInput) { in.git.PRState, in.git.PRURL, in.ws.AutoArchivedPRURL = "merged", "u", "u" }), rules: protocol.WorkspaceCleanupRules{Merged: true}, action: protocol.CleanupKeep, keep: protocol.KeepNoRule},
		{name: "merged, garbage collection without archived days", in: base(func(in *cleanupInput) { in.git.PRState = "merged" }), rules: protocol.WorkspaceCleanupRules{Merged: true}, mode: cleanupMode{gc: true}, action: protocol.CleanupDelete, reason: protocol.CleanupReasonMerged},
		{name: "merged but pinned", in: base(func(in *cleanupInput) { in.git.PRState = "merged"; in.ws.Pinned = true }), rules: protocol.WorkspaceCleanupRules{Merged: true}, mode: cleanupMode{gc: true, merged: true}, action: protocol.CleanupKeep, keep: protocol.KeepPinned},
		{name: "hand-picked without a rule", in: base(func(in *cleanupInput) { in.lastActivity = now }), mode: cleanupMode{manual: true}, action: protocol.CleanupDelete, reason: protocol.CleanupReasonManual},
		{name: "hand-picked dirty worktree", in: base(func(in *cleanupInput) { in.git.Dirty = true }), mode: cleanupMode{manual: true}, action: protocol.CleanupKeep, reason: protocol.CleanupReasonManual, keep: protocol.KeepUncommitted},
		{name: "hand-picked dirty worktree deleted anyway", in: base(func(in *cleanupInput) { in.git.Dirty = true; in.localFiles = risky }), mode: cleanupMode{manual: true, force: true}, action: protocol.CleanupDelete, reason: protocol.CleanupReasonManual},
		{name: "force never overrides a running session", in: base(func(in *cleanupInput) { in.sessionRunning = true }), mode: cleanupMode{manual: true, force: true}, action: protocol.CleanupKeep, reason: protocol.CleanupReasonManual, keep: protocol.KeepSessionRunning},
		{name: "force never overrides a running schedule run", in: base(func(in *cleanupInput) { in.scheduleRun = protocol.ScheduleRunRunning }), mode: cleanupMode{manual: true, force: true}, action: protocol.CleanupKeep, reason: protocol.CleanupReasonManual, keep: protocol.KeepScheduleRunning},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := tc.source
			if source == "" {
				source = protocol.CleanupPolicyGlobal
			}
			got := evaluateCleanup(tc.in, tc.rules, source, now, tc.mode)
			want := cleanupVerdict{action: tc.action, reason: tc.reason, keep: tc.keep, daysLeft: tc.daysLeft}
			if got != want {
				t.Fatalf("evaluateCleanup = %+v, want %+v", got, want)
			}
		})
	}
}

func TestResolveWorkspaceCleanupRules(t *testing.T) {
	cfg := protocol.DaemonConfig{AutoArchiveMerge: true, WorkspaceCleanup: protocol.WorkspaceCleanupConfig{Inactive: protocol.WorkspaceCleanupInactiveRule{Days: 30}}}
	if r, src := protocol.ResolveWorkspaceCleanupRules(cfg, nil); src != protocol.CleanupPolicyGlobal || !r.Merged || r.Inactive.Days != 30 {
		t.Fatalf("global rules = %+v from %s", r, src)
	}
	off := &protocol.Project{Cleanup: &protocol.ProjectWorkspaceCleanup{Mode: protocol.ProjectCleanupOff}}
	if r, src := protocol.ResolveWorkspaceCleanupRules(cfg, off); src != protocol.CleanupPolicyProjectOff || r.AnyEnabled() {
		t.Fatalf("project off = %+v from %s", r, src)
	}
	custom := &protocol.Project{Cleanup: &protocol.ProjectWorkspaceCleanup{Mode: protocol.ProjectCleanupCustom, Rules: &protocol.WorkspaceCleanupRules{WorkspaceCleanupConfig: protocol.WorkspaceCleanupConfig{FinishedArenaLanes: true}}}}
	if r, src := protocol.ResolveWorkspaceCleanupRules(cfg, custom); src != protocol.CleanupPolicyProjectCustom || r.Merged || !r.FinishedArenaLanes {
		t.Fatalf("project custom = %+v from %s", r, src)
	}
	inherit := &protocol.Project{Cleanup: &protocol.ProjectWorkspaceCleanup{Mode: protocol.ProjectCleanupInherit}}
	if _, src := protocol.ResolveWorkspaceCleanupRules(cfg, inherit); src != protocol.CleanupPolicyGlobal {
		t.Fatalf("inherit resolved from %s", src)
	}
}
