//go:build !js

package server

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceCleanupFinishedSwarmWorkers(t *testing.T) {
	repo := seedCheckoutRepo(t)
	d, cl, ctx := startCheckoutDaemon(t)
	base := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "HEAD"))

	workspace := func(branch, from, creator string) protocol.Workspace {
		t.Helper()
		resp, err := d.createWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: from, CallerSessionID: creator, CreatedBy: protocol.ProvenanceMCPSession})
		if err != nil {
			t.Fatal(err)
		}
		waitSetupDone(t, d, resp.Workspace.ID)
		return resp.Workspace
	}
	newSession := func(id string, ws protocol.Workspace, labels map[string]string) protocol.SessionSnapshot {
		t.Helper()
		snap, err := d.sessions.Create(protocol.CreateSessionRequest{SessionID: id, WorkspaceID: ws.ID, Cwd: ws.Cwd, Config: protocol.SessionConfig{Provider: "demo", Mode: "full-access", Title: ws.Title, Labels: labels}})
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	commit := func(ws protocol.Workspace) {
		t.Helper()
		writeFile(t, ws.Cwd, filepath.Base(ws.Branch)+".txt", ws.Branch+"\n")
		gitCmd(t, ws.Cwd, "add", ".")
		gitCmd(t, ws.Cwd, "commit", "-m", "feat: "+ws.Branch)
	}

	leadWS := workspace("lead/work", "main", "")
	lead := newSession("", leadWS, nil)
	goneWS := workspace("lead/gone", "main", "")
	gone := newSession("", goneWS, nil)
	elsewhere := "session-on-another-computer"
	// worker creates a worker of the lead session with one commit of its own.
	worker := func(name, lead string, commits bool, id ...string) protocol.Workspace {
		t.Helper()
		creator := lead
		if lead == elsewhere {
			creator = ""
		}
		ws := workspace("swarm/"+name, base, creator)
		newSession(strings.Join(id, ""), ws, map[string]string{session.LabelSwarm: lead})
		if commits {
			commit(ws)
		}
		return ws
	}
	merge := func(into string, ws protocol.Workspace) {
		t.Helper()
		gitCmd(t, into, "merge", "--no-ff", "-m", "merge "+ws.Branch, ws.Branch)
	}
	// openTask adds a swarm with one task that is not done and returns the ID its worker gets; a queued one waits, as after a pause.
	openTask := func(queued bool) string {
		t.Helper()
		hold := time.Now().Add(time.Hour)
		sw, err := d.sessions.OpenSwarm(store.Swarm{CallerSessionID: lead.ID}, []store.SwarmTask{{Title: "open", Prompt: "work", NotBefore: &hold}})
		if err != nil {
			t.Fatal(err)
		}
		_, tasks, _, _ := d.sessions.SwarmState(sw.ID)
		if !queued {
			d.sessions.SwarmTaskStarted(tasks[0].ID)
		}
		return tasks[0].ChildSessionID
	}

	want := map[string]bool{}
	byName := map[string]protocol.Workspace{}
	expect := func(ws protocol.Workspace, taken bool) { want[ws.Title], byName[ws.Title] = taken, ws }

	merged := worker("merged", lead.ID, true)
	merge(leadWS.Cwd, merged)
	expect(merged, true)
	unmerged := worker("unmerged", lead.ID, true)
	expect(unmerged, false)
	squashed := worker("squashed", lead.ID, true)
	gitCmd(t, leadWS.Cwd, "merge", "--squash", squashed.Branch)
	gitCmd(t, leadWS.Cwd, "commit", "-m", "feat: squashed")
	expect(squashed, false)
	empty := worker("empty", lead.ID, false)
	expect(empty, true)
	later := worker("later-commit", lead.ID, true)
	merge(leadWS.Cwd, later)
	writeFile(t, later.Cwd, "more.txt", "more\n")
	gitCmd(t, later.Cwd, "add", ".")
	gitCmd(t, later.Cwd, "commit", "-m", "feat: more")
	expect(later, false)
	detached := worker("detached", lead.ID, true)
	merge(leadWS.Cwd, detached)
	gitCmd(t, detached.Cwd, "checkout", "--detach")
	expect(detached, false)
	switched := worker("switched", lead.ID, true)
	gitCmd(t, switched.Cwd, "checkout", "-b", "swarm/other", base)
	expect(switched, false)

	running := worker("running-task", lead.ID, false, openTask(false))
	expect(running, false)
	paused := worker("paused-task", lead.ID, true, openTask(true))
	merge(leadWS.Cwd, paused)
	expect(paused, false)

	waiting := worker("later-message", lead.ID, true, "se-later")
	merge(leadWS.Cwd, waiting)
	if _, err := d.sessions.AddLater(protocol.LaterAddRequest{SessionID: "se-later", Text: "go on", SendAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	expect(waiting, false)

	shared := worker("user-session", lead.ID, true)
	merge(leadWS.Cwd, shared)
	newSession("", shared, nil)
	expect(shared, false)
	painter := workspace("swarm/painter", base, lead.ID)
	newSession("", painter, map[string]string{session.LabelSwarm: lead.ID, protocol.LabelCanvas: lead.ID, protocol.LabelPainter: "true"})
	expect(painter, true)
	pointed := workspace("swarm/pointed", base, lead.ID)
	newSession("", pointed, map[string]string{session.LabelSwarm: lead.ID, protocol.LabelCanvas: lead.ID})
	commit(pointed)
	expect(pointed, false)
	// The lead of these painters shared its own workspace with them and is deleted.
	sharedCanvas := workspace("swarm/shared-canvas", base, "")
	newSession("", sharedCanvas, map[string]string{session.LabelSwarm: elsewhere, protocol.LabelCanvas: elsewhere})
	expect(sharedCanvas, false)
	none := workspace("feat/no-session", base, lead.ID)
	expect(none, false)

	goneMerged := worker("gone-in-main", gone.ID, true)
	merge(repo, goneMerged)
	expect(goneMerged, true)
	goneOpen := worker("gone-in-lead-only", gone.ID, true)
	merge(goneWS.Cwd, goneOpen)
	expect(goneOpen, false)
	farMerged := worker("far-in-main", elsewhere, true)
	merge(repo, farMerged)
	expect(farMerged, true)
	farEmpty := worker("far-empty", elsewhere, false)
	expect(farEmpty, false)
	farOpen := worker("far-open", elsewhere, true)
	expect(farOpen, false)
	if err := d.sessions.Delete(gone.ID); err != nil {
		t.Fatal(err)
	}

	dirty := worker("dirty", lead.ID, true)
	merge(leadWS.Cwd, dirty)
	writeFile(t, dirty.Cwd, "app.txt", "half done\n")

	verdict := func(ws protocol.Workspace) cleanupVerdict {
		t.Helper()
		cc, err := d.loadCleanupContext()
		if err != nil {
			t.Fatal(err)
		}
		_, v, _ := d.evaluateWorkspace(ctx, cc, ws, cleanupMode{}, time.Now().Add(2*cleanupGrace))
		return v
	}
	if v := verdict(merged); v.action != protocol.CleanupKeep || v.keep != protocol.KeepRulesOff {
		t.Fatalf("with the default rules = %+v", v)
	}
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.WorkspaceCleanup.FinishedSwarmWorkers = true }); err != nil {
		t.Fatal(err)
	}
	for name, taken := range want {
		v := verdict(byName[name])
		if taken && (v.action != protocol.CleanupDelete || v.reason != protocol.CleanupReasonSwarmWorker) {
			t.Errorf("%s = %+v, want it deleted", name, v)
		}
		if !taken && (v.action != protocol.CleanupKeep || v.keep != protocol.KeepNoRule) {
			t.Errorf("%s = %+v, want it kept", name, v)
		}
	}
	if v := verdict(dirty); v.keep != protocol.KeepUncommitted || v.reason != protocol.CleanupReasonSwarmWorker {
		t.Errorf("dirty worker = %+v", v)
	}

	// A project can opt out, and another can use the rule while it is off for the daemon.
	project, ok, err := d.store.GetProject(merged.ProjectID)
	if err != nil || !ok {
		t.Fatalf("project: %v", err)
	}
	project.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: protocol.ProjectCleanupOff}
	if _, err := d.store.SaveProject(project); err != nil {
		t.Fatal(err)
	}
	if v := verdict(merged); v.keep != protocol.KeepProjectOff {
		t.Errorf("project off = %+v", v)
	}
	project.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: protocol.ProjectCleanupCustom, Rules: &protocol.WorkspaceCleanupRules{WorkspaceCleanupConfig: protocol.WorkspaceCleanupConfig{FinishedSwarmWorkers: true}}}
	if _, err := d.store.SaveProject(project); err != nil {
		t.Fatal(err)
	}
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.WorkspaceCleanup.FinishedSwarmWorkers = false }); err != nil {
		t.Fatal(err)
	}
	if v := verdict(merged); v.action != protocol.CleanupDelete {
		t.Errorf("project custom = %+v", v)
	}

	// Picked by hand the grace hour does not count, so the deletion itself can be checked. Only the lead's branch has the commit, so the worker's branch stays.
	head := strings.TrimSpace(gitCmd(t, merged.Cwd, "rev-parse", "HEAD"))
	run, err := cl.RunWorkspaceCleanup(ctx, protocol.WorkspaceCleanupRunRequest{WorkspaceIDs: []string{merged.ID, empty.ID, unmerged.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if row := cleanupRow(t, run, merged.ID); row.Outcome != protocol.CleanupRemoved || row.Reason != protocol.CleanupReasonSwarmWorker || row.BranchKept != merged.Branch || isDir(merged.Cwd) {
		t.Errorf("merged row = %+v", row)
	}
	if got := strings.TrimSpace(gitCmd(t, repo, "rev-parse", merged.Branch)); got != head {
		t.Errorf("%s is at %s, want %s", merged.Branch, got, head)
	}
	if row := cleanupRow(t, run, empty.ID); row.Outcome != protocol.CleanupRemoved || row.BranchKept != "" || isDir(empty.Cwd) {
		t.Errorf("empty row = %+v", row)
	}
	if row := cleanupRow(t, run, unmerged.ID); row.Outcome != protocol.CleanupKept || row.Keep != protocol.KeepUnpushed || !isDir(unmerged.Cwd) {
		t.Errorf("unmerged row = %+v", row)
	}
}
