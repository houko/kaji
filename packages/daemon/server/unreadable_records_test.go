//go:build !js

package server

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// damageRecords cuts off the saved record of the given row of a stopped daemon.
func damageRecords(t *testing.T, home, table string, ids ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, id := range ids {
		res, err := db.Exec(`UPDATE `+table+` SET data = ? WHERE id = ?`, damagedRecord, id)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("no row %s in %s", id, table)
		}
	}
}

const damagedRecord = `{"id":"cut o`

func startAt(t *testing.T, home string) (*Daemon, *client.Client, context.Context) {
	t.Helper()
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return d, cl, ctx
}

// A daemon starts with damaged records, and nothing it cleans up belongs to one of them.
func TestDaemonStartsWithDamagedRecordsAndCleansUpAroundThem(t *testing.T) {
	repo, otherRepo := seedCheckoutRepo(t), seedCheckoutRepo(t)
	home := t.TempDir()
	d, cl, ctx := startAt(t, home)
	create := func(repo, branch string) protocol.Workspace {
		t.Helper()
		resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		waitSetupDone(t, d, resp.Workspace.ID)
		return backdateWorkspace(t, d, resp.Workspace.ID, 10)
	}
	stale := create(repo, "feat/stale")
	damaged := create(repo, "feat/damaged")
	withSession := create(repo, "feat/session")
	ofProject := create(otherRepo, "feat/project")
	// sharing works in the directory of the workspace that gets damaged.
	sharing := damaged
	sharing.ID = "ws-sharing"
	if _, err := d.store.SaveWorkspace(sharing); err != nil {
		t.Fatal(err)
	}
	if _, err := d.store.SaveSession(protocol.SessionSnapshot{ID: "se-damaged", WorkspaceID: withSession.ID, Cwd: withSession.Cwd, Provider: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.store.AppendTimelineRow("se-damaged", 0, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.AutoArchiveMerge = true
		c.WorkspaceCleanup = protocol.WorkspaceCleanupConfig{Inactive: protocol.WorkspaceCleanupInactiveRule{Days: 3, Action: protocol.CleanupDelete}}
	}); err != nil {
		t.Fatal(err)
	}
	_ = cl.Close()
	d.Close()
	damageRecords(t, home, "workspaces", damaged.ID)
	damageRecords(t, home, "sessions", "se-damaged")
	damageRecords(t, home, "projects", ofProject.ProjectID)

	d, cl, ctx = startAt(t, home)
	list, err := cl.ListWorkspaces(ctx, true)
	if err != nil || len(list) != 4 {
		t.Fatalf("workspaces = %+v, %v", list, err)
	}
	run, err := d.runWorkspaceCleanup("scheduled", protocol.WorkspaceCleanupRunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if row := cleanupRow(t, run, stale.ID); row.Outcome != protocol.CleanupRemoved || isDir(stale.Cwd) {
		t.Fatalf("the workspace that nothing protects: %+v", row)
	}
	if row := cleanupRow(t, run, sharing.ID); row.Keep != protocol.KeepSharedWorktree {
		t.Fatalf("the directory of a damaged workspace: %+v", row)
	}
	if row := cleanupRow(t, run, withSession.ID); row.Keep != protocol.KeepSessionRunning {
		t.Fatalf("the directory of a damaged session: %+v", row)
	}
	if ofProjectNow, ok, err := d.store.GetWorkspace(ofProject.ID); err != nil || !ok || ofProjectNow.Archived || d.workspaceMergedRuleOn(ofProjectNow) {
		t.Fatalf("a workspace of a damaged project was cleaned up by rules nobody knows: %+v, %v", ofProjectNow, err)
	}

	// The user's own archive keeps the directory as well while a damaged record needs it.
	for _, id := range []string{sharing.ID, ofProject.ID} {
		ws, ok, err := d.store.GetWorkspace(id)
		if err != nil || !ok {
			t.Fatal(err)
		}
		if _, err := d.archiveWorkspaceContents(ws, true, true); err != nil {
			t.Fatal(err)
		}
		d.waitWorktreeRemoval(id)
	}
	for _, ws := range []protocol.Workspace{damaged, withSession, ofProject} {
		if !isDir(ws.Cwd) {
			t.Errorf("the directory of %s was deleted", ws.Branch)
		}
	}
	if branch := d.cleanupDeletableBranch(stale); branch != "" {
		t.Errorf("branch %s would be deleted although the damaged workspace may be on it", branch)
	}
	if err := d.assertWorkspaceAutomationAllowed(damaged.ID, damaged.Cwd); err == nil {
		t.Error("scripts run in a workspace that may be untrusted")
	}
	if rows, _, _, err := d.store.FetchTimeline("se-damaged", 0, 10, false); err != nil || len(rows) != 1 {
		t.Errorf("the damaged session's timeline = %+v, %v", rows, err)
	}
	_ = cl.Close()
	d.Close()

	db, err := sql.Open("sqlite", filepath.Join(home, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for table, id := range map[string]string{"workspaces": damaged.ID, "sessions": "se-damaged", "projects": ofProject.ProjectID} {
		var raw string
		if err := db.QueryRow(`SELECT data FROM `+table+` WHERE id = ?`, id).Scan(&raw); err != nil || raw != damagedRecord {
			t.Errorf("the damaged row in %s became %q, %v", table, raw, err)
		}
	}
}

// A folder whose project cannot be read is not opened as if it had none: a workspace that asked for a worktree would work in the main checkout.
func TestDamagedProjectGetsNoWorkspace(t *testing.T) {
	repo := seedCheckoutRepo(t)
	home := t.TempDir()
	d, cl, ctx := startAt(t, home)
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	_ = cl.Close()
	d.Close()
	damageRecords(t, home, "projects", proj.ID)

	_, cl, ctx = startAt(t, home)
	if p, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo}); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("adding the folder again = %+v, %v", p, err)
	}
	for _, req := range []protocol.CreateWorkspaceRequest{
		{Cwd: repo, CreateWorktree: true, BranchName: "feat/a"},
		{ProjectID: proj.ID, Cwd: repo, CreateWorktree: true, BranchName: "feat/b"},
	} {
		if resp, err := cl.CreateWorkspace(ctx, req); err == nil || !strings.Contains(err.Error(), "cannot be read") {
			t.Errorf("worktree of the damaged project = %+v, %v", resp.Workspace, err)
		}
	}
	if list, err := cl.ListWorkspaces(ctx, true); err != nil || len(list) != 0 {
		t.Errorf("workspaces = %+v, %v", list, err)
	}
}
