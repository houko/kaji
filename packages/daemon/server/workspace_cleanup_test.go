//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// backdateWorkspace moves a workspace's creation, its only activity in these tests, days into the past.
func backdateWorkspace(t *testing.T, d *Daemon, id string, days int) protocol.Workspace {
	t.Helper()
	ws, ok, err := d.store.GetWorkspace(id)
	if err != nil || !ok {
		t.Fatalf("workspace %s: %v", id, err)
	}
	ws.CreatedAt = time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	saved, err := d.store.SaveWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// waitSetupDone waits for a new worktree's setup run, which keeps the workspace from cleanup while it runs.
func waitSetupDone(t *testing.T, d *Daemon, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for d.setupRunning(id) {
		if time.Now().After(deadline) {
			t.Fatalf("setup of %s still running", id)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func cleanupRow(t *testing.T, run protocol.WorkspaceCleanupRun, id string) protocol.WorkspaceCleanupRunRow {
	t.Helper()
	i := slices.IndexFunc(run.Rows, func(r protocol.WorkspaceCleanupRunRow) bool { return r.WorkspaceID == id })
	if i < 0 {
		t.Fatalf("run has no row for %s: %+v", id, run.Rows)
	}
	return run.Rows[i]
}

func TestWorkspaceCleanupPreviewRunAndReport(t *testing.T) {
	repo := seedCheckoutRepo(t)
	writeFile(t, repo, ".gitignore", ".env\nnode_modules/\n")
	writeFile(t, repo, ".env", "API_URL=https://api.example.test\n")
	gitCmd(t, repo, "add", ".gitignore")
	gitCmd(t, repo, "commit", "-m", "chore: ignore env")
	d, cl, ctx := startCheckoutDaemon(t)

	create := func(branch string) protocol.Workspace {
		t.Helper()
		resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		return resp.Workspace
	}
	stale, dirty, envEdited, fresh := create("feat/stale"), create("feat/dirty"), create("feat/env"), create("feat/fresh")
	for _, id := range []string{stale.ID, dirty.ID, envEdited.ID} {
		backdateWorkspace(t, d, id, 5)
	}
	writeFile(t, stale.Cwd, "node_modules.txt", "")
	gitCmd(t, stale.Cwd, "add", "node_modules.txt")
	gitCmd(t, stale.Cwd, "commit", "-m", "feat: stale work")
	gitCmd(t, repo, "merge", "--no-ff", "-m", "merge stale", "feat/stale")
	for _, ws := range []protocol.Workspace{stale, dirty, envEdited, fresh} {
		waitSetupDone(t, d, ws.ID)
	}
	writeFile(t, dirty.Cwd, "app.txt", "half done\n")
	writeFile(t, envEdited.Cwd, ".env", "API_URL=http://localhost:4000\n")

	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.WorkspaceCleanup = protocol.WorkspaceCleanupConfig{Inactive: protocol.WorkspaceCleanupInactiveRule{Days: 3, Action: protocol.CleanupDelete}}
	}); err != nil {
		t.Fatal(err)
	}

	// 1. The preview names what a run would do and why the rest stay, without touching anything.
	preview, err := cl.PreviewWorkspaceCleanup(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	verdicts := map[string]protocol.WorkspaceCleanupCandidate{}
	for _, c := range preview.Candidates {
		verdicts[c.WorkspaceID] = c
	}
	expect := map[string][2]string{
		stale.ID:     {string(protocol.CleanupDelete), ""},
		dirty.ID:     {string(protocol.CleanupKeep), string(protocol.KeepUncommitted)},
		envEdited.ID: {string(protocol.CleanupKeep), string(protocol.KeepLocalFiles)},
		fresh.ID:     {string(protocol.CleanupKeep), string(protocol.KeepWaiting)},
	}
	for id, want := range expect {
		c, ok := verdicts[id]
		if !ok || string(c.Action) != want[0] || string(c.Keep) != want[1] {
			t.Fatalf("preview of %s = %+v, want %v", id, c, want)
		}
	}
	if c := verdicts[envEdited.ID]; c.LocalFiles == nil || c.LocalFiles.Total != 1 {
		t.Fatalf("preview local files = %+v, want the edited .env", c.LocalFiles)
	}
	if !isDir(stale.Cwd) {
		t.Fatal("preview removed a worktree")
	}

	// 2. The disk usage scan measures each worktree and feeds the preview's sizes.
	var (
		progressMu sync.Mutex
		progress   []protocol.WorkspaceSpaceProgress
	)
	space, err := cl.ScanWorkspaceSpace(ctx, protocol.WorkspaceSpaceScanRequest{}, func(p protocol.WorkspaceSpaceProgress) {
		progressMu.Lock()
		progress = append(progress, p)
		progressMu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(space.Workspaces) != 4 || space.TotalBytes == 0 {
		t.Fatalf("space scan = %+v", space)
	}
	progressMu.Lock()
	if len(progress) != 4 || progress[len(progress)-1].Done != 4 || progress[0].Total != 4 {
		t.Fatalf("space progress events = %+v", progress)
	}
	progressMu.Unlock()
	if preview, err = cl.PreviewWorkspaceCleanup(ctx, ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range preview.Candidates {
		if !c.SizeKnown || c.SizeBytes == 0 {
			t.Fatalf("preview after the scan lacks the size of %s: %+v", c.WorkspaceID, c)
		}
	}

	// 3. A rule run re-checks and removes only the stale worktree, deleting its merged branch.
	run, err := cl.RunWorkspaceCleanup(ctx, protocol.WorkspaceCleanupRunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if row := cleanupRow(t, run, stale.ID); row.Outcome != protocol.CleanupRemoved || row.BranchKept != "" || row.SizeBytes == 0 {
		t.Fatalf("stale row = %+v", row)
	}
	if isDir(stale.Cwd) {
		t.Fatal("stale worktree still on disk")
	}
	if out := gitCmd(t, repo, "branch", "--list", "feat/stale"); strings.TrimSpace(out) != "" {
		t.Fatalf("merged branch kept: %q", out)
	}
	if row := cleanupRow(t, run, dirty.ID); row.Outcome != protocol.CleanupKept || row.Keep != protocol.KeepUncommitted {
		t.Fatalf("dirty row = %+v", row)
	}
	if row := cleanupRow(t, run, envEdited.ID); row.Outcome != protocol.CleanupKept || row.Keep != protocol.KeepLocalFiles {
		t.Fatalf("env row = %+v", row)
	}
	if run.Removed != 1 || run.Failed != 0 || run.FreedBytes == 0 {
		t.Fatalf("run counts = %+v", run)
	}
	if _, err := os.Stat(filepath.Join(envEdited.Cwd, ".env")); err != nil {
		t.Fatalf("the kept worktree lost its .env: %v", err)
	}

	// 4. Deleting a hand-picked worktree anyway keeps its unmerged branch for review, and the review force-deletes it.
	run, err = cl.RunWorkspaceCleanup(ctx, protocol.WorkspaceCleanupRunRequest{WorkspaceIDs: []string{dirty.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if row := cleanupRow(t, run, dirty.ID); row.Outcome != protocol.CleanupKept || row.Keep != protocol.KeepUncommitted {
		t.Fatalf("hand-picked dirty row without force = %+v", row)
	}
	gitCmd(t, dirty.Cwd, "commit", "-am", "feat: unmerged work")
	run, err = cl.RunWorkspaceCleanup(ctx, protocol.WorkspaceCleanupRunRequest{WorkspaceIDs: []string{dirty.ID}, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	row := cleanupRow(t, run, dirty.ID)
	if row.Outcome != protocol.CleanupRemoved || row.BranchKept != "feat/dirty" || row.BranchError == "" {
		t.Fatalf("forced row = %+v", row)
	}
	if kept := run.KeptBranches(); len(kept) != 1 {
		t.Fatalf("kept branches = %+v", kept)
	}
	if out := gitCmd(t, repo, "log", "-1", "--format=%s", "feat/dirty"); out != "feat: unmerged work\n" {
		t.Fatalf("unmerged branch lost its commit: %q", out)
	}
	// Work that came after the cleanup is not what the user chose to delete.
	kept := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "feat/dirty"))
	if row.BranchCommit != kept {
		t.Fatalf("kept branch at %q, want %q", row.BranchCommit, kept)
	}
	gitCmd(t, repo, "branch", "-f", "feat/dirty", "main")
	moved, err := cl.DeleteKeptBranches(ctx, []protocol.WorkspaceCleanupBranchRef{{WorkspaceID: dirty.ID, Branch: "feat/dirty"}})
	if err != nil || len(moved.Results) != 1 || moved.Results[0].Deleted || !strings.Contains(moved.Results[0].Error, "moved") {
		t.Fatalf("deleting a moved branch = %+v, %v", moved.Results, err)
	}
	gitCmd(t, repo, "branch", "-f", "feat/dirty", kept)
	branches, err := cl.DeleteKeptBranches(ctx, []protocol.WorkspaceCleanupBranchRef{{WorkspaceID: dirty.ID, Branch: "feat/dirty"}, {WorkspaceID: fresh.ID, Branch: "feat/fresh"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(branches.Results) != 2 || !branches.Results[0].Deleted || branches.Results[0].Commit != kept || branches.Results[1].Deleted {
		t.Fatalf("delete kept branches = %+v (an active workspace's branch must stay)", branches.Results)
	}
	if out := gitCmd(t, repo, "branch", "--list", "feat/dirty", "feat/fresh"); !strings.Contains(out, "feat/fresh") || strings.Contains(out, "feat/dirty") {
		t.Fatalf("branches after review = %q", out)
	}

	// 5. The report keeps the runs newest first and says when the next daily run is due.
	report, err := cl.WorkspaceCleanupReport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Runs) != 3 || report.Runs[0].ID != run.ID || report.NextRunAt == nil || report.Running {
		t.Fatalf("report = %+v", report)
	}
}

func TestWorkspaceCleanupProjectOverrideAndMergedLatch(t *testing.T) {
	repo := seedCheckoutRepo(t)
	d, cl, ctx := startCheckoutDaemon(t)
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "wt", CreateWorktree: true, BranchName: "feat/override", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	waitSetupDone(t, d, resp.Workspace.ID)
	ws := backdateWorkspace(t, d, resp.Workspace.ID, 10)
	if !d.mergedCleanupRuleOn() {
		t.Fatal("merged rule off by default")
	}
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.AutoArchiveMerge = false }); err != nil {
		t.Fatal(err)
	}

	// A project's custom merged rule alone keeps the auto-archive latch watching.
	proj, ok, err := d.store.GetProject(ws.ProjectID)
	if err != nil || !ok {
		t.Fatalf("project: %v", err)
	}
	proj.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: protocol.ProjectCleanupCustom, Rules: &protocol.WorkspaceCleanupRules{Merged: true}}
	if _, err := cl.UpdateProject(ctx, proj); err != nil {
		t.Fatal(err)
	}
	if !d.mergedCleanupRuleOn() || !d.workspaceMergedRuleOn(ws) {
		t.Fatal("project merged rule not seen by the latch")
	}
	// A remote client cannot store an override the daemon could not run with.
	bad := proj
	bad.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: protocol.ProjectCleanupCustom, Rules: &protocol.WorkspaceCleanupRules{WorkspaceCleanupConfig: protocol.WorkspaceCleanupConfig{KeepWhen: "never"}}}
	if _, err := cl.UpdateProject(ctx, bad); err == nil {
		t.Fatal("UpdateProject accepted an invalid keep_when")
	}
	bad.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: "sometimes"}
	if _, err := cl.UpdateProject(ctx, bad); err == nil {
		t.Fatal("UpdateProject accepted an invalid cleanup mode")
	}

	// The project's rules decide: its merged rule matches the PR the poller stored, while the daemon-wide rules stay off.
	ws.CheckoutStatus = &protocol.CheckoutStatus{IsGitRepo: true, Branch: ws.Branch, PullRequest: &protocol.PullRequestInfo{Number: 7, State: "merged", URL: "https://example.test/pr/7"}}
	cc, err := d.loadCleanupContext()
	if err != nil {
		t.Fatal(err)
	}
	_, v, _ := d.evaluateWorkspace(context.Background(), cc, ws, cleanupMode{}, time.Now())
	if v.action != protocol.CleanupDelete || v.reason != protocol.CleanupReasonMerged {
		t.Fatalf("custom project verdict = %+v", v)
	}
	proj.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: protocol.ProjectCleanupOff}
	if _, err := cl.UpdateProject(ctx, proj); err != nil {
		t.Fatal(err)
	}
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.AutoArchiveMerge = true }); err != nil {
		t.Fatal(err)
	}
	if cc, err = d.loadCleanupContext(); err != nil {
		t.Fatal(err)
	}
	_, v, _ = d.evaluateWorkspace(context.Background(), cc, ws, cleanupMode{}, time.Now())
	if v.action != protocol.CleanupKeep || v.keep != protocol.KeepProjectOff || d.workspaceMergedRuleOn(ws) {
		t.Fatalf("project off verdict = %+v", v)
	}
}

// TestWorkspaceCleanupSquashMerged removes a worktree and its branch once the base branch has the work through a squash merge, which leaves the branch's own commits unmerged for git, and keeps the one whose work is nowhere else.
func TestWorkspaceCleanupSquashMerged(t *testing.T) {
	repo := seedCheckoutRepo(t)
	d, cl, ctx := startCheckoutDaemon(t)
	ids := map[string]protocol.Workspace{}
	for _, branch := range []string{"feat/squashed", "feat/open"} {
		resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		ws := resp.Workspace
		ids[branch] = ws
		waitSetupDone(t, d, ws.ID)
		backdateWorkspace(t, d, ws.ID, 5)
		for _, body := range []string{"half\n", "half\nwhole\n"} {
			writeFile(t, ws.Cwd, filepath.Base(branch)+".txt", body)
			gitCmd(t, ws.Cwd, "add", ".")
			gitCmd(t, ws.Cwd, "commit", "-m", "feat: step")
		}
	}
	gitCmd(t, repo, "merge", "--squash", "feat/squashed")
	gitCmd(t, repo, "commit", "-m", "feat: squashed (#1)")
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.WorkspaceCleanup = protocol.WorkspaceCleanupConfig{Inactive: protocol.WorkspaceCleanupInactiveRule{Days: 3, Action: protocol.CleanupDelete}}
	}); err != nil {
		t.Fatal(err)
	}

	run, err := cl.RunWorkspaceCleanup(ctx, protocol.WorkspaceCleanupRunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	squashed, open := ids["feat/squashed"], ids["feat/open"]
	if row := cleanupRow(t, run, squashed.ID); row.Outcome != protocol.CleanupRemoved || row.BranchKept != "" || isDir(squashed.Cwd) {
		t.Fatalf("squash-merged row = %+v", row)
	}
	if row := cleanupRow(t, run, open.ID); row.Outcome != protocol.CleanupKept || row.Keep != protocol.KeepUnpushed || !isDir(open.Cwd) {
		t.Fatalf("unmerged row = %+v", row)
	}
	if out := strings.TrimSpace(gitCmd(t, repo, "branch", "--list", "feat/squashed", "feat/open", "--format=%(refname:short)")); out != "feat/open" {
		t.Fatalf("branches after the cleanup = %q, want only feat/open", out)
	}
}
