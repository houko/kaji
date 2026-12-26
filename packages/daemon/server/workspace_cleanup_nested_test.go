//go:build !js

package server

import (
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A gitignored folder can hold a repository of its own. git removes it with the worktree without a word, so work that is only there must keep the worktree, whatever level of local files the user lets go.
func TestCleanupKeepsWorkOfRepositoriesInAWorktree(t *testing.T) {
	repo := seedCheckoutRepo(t)
	writeFile(t, repo, ".gitignore", "libs/\nvendor/\n")
	gitCmd(t, repo, "add", ".gitignore")
	gitCmd(t, repo, "commit", "-m", "chore: ignore other repositories")
	origin := t.TempDir()
	gitCmd(t, origin, "init", "--bare", "-b", "main")
	seed := t.TempDir()
	gitCmd(t, seed, "init", "-b", "main")
	writeFile(t, seed, "tool.txt", "one\n")
	gitCmd(t, seed, "add", ".")
	gitCmd(t, seed, "commit", "-m", "feat: tool")
	gitCmd(t, seed, "push", origin, "main")
	d, cl, ctx := startCheckoutDaemon(t)

	edit := func(dir string) { writeFile(t, dir, "tool.txt", "half done\n") }
	commit := func(dir string) {
		edit(dir)
		gitCmd(t, dir, "commit", "-am", "feat: more")
	}
	for _, c := range []struct {
		name, at string
		work     func(dir string)
		keepWhen protocol.WorkspaceCleanupKeepWhen
		removed  bool
	}{
		{"changes, local files may go", "libs/tool", edit, protocol.KeepWhenUnpushed, false},
		{"commits, local files may go", "libs/tool", commit, protocol.KeepWhenUnpushed, false},
		{"commits, only uncommitted changes are kept", "libs/tool", commit, protocol.KeepWhenUncommitted, false},
		{"changes in a folder that a build makes again", "vendor/tool", edit, protocol.KeepWhenAnyLocalFiles, false},
		{"commits in a folder that a build makes again", "vendor/acme/tool", commit, protocol.KeepWhenAnyLocalFiles, false},
		{"nothing that is only there", "vendor/tool", nil, protocol.KeepWhenAnyLocalFiles, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := d.cfgMgr.UpdateConfig(func(cfg *protocol.DaemonConfig) {
				cfg.WorkspaceCleanup = protocol.WorkspaceCleanupConfig{KeepWhen: c.keepWhen, Inactive: protocol.WorkspaceCleanupInactiveRule{Days: 3, Action: protocol.CleanupDelete}}
			}); err != nil {
				t.Fatal(err)
			}
			branch := "feat/" + filepath.Base(t.Name())
			resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: c.name, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
			if err != nil {
				t.Fatal(err)
			}
			ws := resp.Workspace
			waitSetupDone(t, d, ws.ID)
			nested := filepath.Join(ws.Cwd, filepath.FromSlash(c.at))
			gitCmd(t, ws.Cwd, "clone", "-q", origin, nested)
			if c.work != nil {
				c.work(nested)
			}
			backdateWorkspace(t, d, ws.ID, 5)
			run, err := cl.RunWorkspaceCleanup(ctx, protocol.WorkspaceCleanupRunRequest{})
			if err != nil {
				t.Fatal(err)
			}
			row := cleanupRow(t, run, ws.ID)
			if isDir(nested) == c.removed {
				t.Fatalf("the repository is still there: %v; row = %+v", isDir(nested), row)
			}
			if c.removed {
				return
			}
			if row.Outcome != protocol.CleanupKept || row.Keep != protocol.KeepNestedRepository {
				t.Errorf("row = %+v", row)
			}
			if cur, ok, err := d.store.GetWorkspace(ws.ID); err != nil || !ok || cur.Archived {
				t.Errorf("the kept workspace = %+v, %v", cur, err)
			}
			if _, err := cl.RunWorkspaceCleanup(ctx, protocol.WorkspaceCleanupRunRequest{WorkspaceIDs: []string{ws.ID}, Force: true}); err != nil || isDir(ws.Cwd) {
				t.Errorf("deleting it anyway: %v, still there: %v", err, isDir(ws.Cwd))
			}
		})
	}
}
