//go:build !js

package server_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorktreeSharedDirectoriesAndAtRiskArchive(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	rec := &setupRecorder{}
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{OnWorkspaceSetupProgress: rec.record})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	repo := filepath.Join(t.TempDir(), "shop")
	files := map[string]string{
		".gitignore": "node_modules/\n.venv/\n.env\nsecrets/\n",
		"kaji.yaml":  "worktree:\n  sharedDirectories:\n    - .venv\n    - docs\n",
		"docs/a.md":  "tracked\n",
	}
	for name, body := range files {
		writeTestFile(t, filepath.Join(repo, name), body)
	}
	lifecycleGit(t, repo, "init", "-b", "main")
	lifecycleGit(t, repo, "add", ".")
	lifecycleGit(t, repo, "commit", "-m", "initial")
	writeTestFile(t, filepath.Join(repo, "node_modules", "left-pad", "index.js"), "module.exports = 1\n")
	writeTestFile(t, filepath.Join(repo, ".venv", "pyvenv.cfg"), "home = /usr/bin\n")
	writeTestFile(t, filepath.Join(repo, ".env"), "API_URL=https://api.example.test\n")

	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	proj.SharedPaths = []string{"node_modules"}
	if _, err := cl.UpdateProject(ctx, proj); err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, CreateWorktree: true, BranchName: "feat/shared"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace

	// 1. The repository's and the project's shared directories are linked; a tracked directory is reported as skipped in the setup progress.
	done := rec.waitStatus(t, ws.ID, protocol.SetupCompleted)
	want := []protocol.WorktreeSharedDirectory{
		{Path: ".venv", Linked: true},
		{Path: "docs", Reason: protocol.SharedDirSkipExists},
		{Path: "node_modules", Linked: true},
	}
	if !slices.Equal(done.Detail.SharedDirectories, want) {
		t.Fatalf("setup shared directories = %+v, want %+v", done.Detail.SharedDirectories, want)
	}
	for _, p := range []string{"node_modules/left-pad/index.js", ".venv/pyvenv.cfg"} {
		if _, err := os.Stat(filepath.Join(ws.Cwd, p)); err != nil {
			t.Fatalf("expected %s through the shared link: %v", p, err)
		}
	}

	// The repository list comes from the main checkout: a worktree's own kaji.yaml (a fork's branch) cannot pick other main checkout directories to link.
	writeTestFile(t, filepath.Join(repo, "secrets", "token"), "local\n")
	writeTestFile(t, filepath.Join(ws.Cwd, "kaji.yaml"), "worktree:\n  sharedDirectories:\n    - secrets\n")
	before := rec.count()
	if _, err := cl.RunWorkspaceSetup(ctx, ws.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "setup re-run", func() bool { return rec.count() > before && rec.lastStatus(ws.ID) == protocol.SetupCompleted })
	if _, err := os.Lstat(filepath.Join(ws.Cwd, "secrets")); !os.IsNotExist(err) {
		t.Fatalf("a worktree's own config linked a main checkout directory: %v", err)
	}
	lifecycleGit(t, ws.Cwd, "checkout", "--", "kaji.yaml")

	// 2. An edited .env is reported before archiving and blocks removal without force, changing nothing.
	writeTestFile(t, filepath.Join(ws.Cwd, ".env"), "API_URL=http://localhost:4000\n")
	insp, err := cl.InspectWorkspaceArchive(ctx, ws.ID)
	if err != nil || insp.LocalFiles.Total != 1 || insp.LocalFiles.Unsaved[0] != ".env" {
		t.Fatalf("InspectWorkspaceArchive = %+v err=%v", insp, err)
	}
	if _, err := cl.ArchiveWorkspace(ctx, ws.ID, true, false); err == nil || !strings.Contains(err.Error(), ".env") {
		t.Fatalf("expected the archive refused over .env, got %v", err)
	}
	if cur, _ := cl.ListWorkspaces(ctx, false); !slices.ContainsFunc(cur, func(w protocol.Workspace) bool { return w.ID == ws.ID && !w.Archived }) {
		t.Fatal("a refused archive must leave the workspace active")
	}
	_, err = cl.ArchiveWorktree(ctx, protocol.WorktreeArchiveRequest{RepoRoot: repo, Name: "feat/shared"})
	var atRisk *protocol.AtRiskLocalFilesError
	if !errors.As(err, &atRisk) || atRisk.Files.Unsaved[0] != ".env" {
		t.Fatalf("expected worktree.archive to return the at-risk files, got %v", err)
	}

	// 3. Archive anyway removes the worktree but never the shared targets.
	if _, err := cl.ArchiveWorkspace(ctx, ws.ID, true, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "worktree removal", func() bool {
		_, err := os.Stat(ws.Cwd)
		return os.IsNotExist(err)
	})
	for _, p := range []string{"node_modules/left-pad/index.js", ".venv/pyvenv.cfg"} {
		if _, err := os.Stat(filepath.Join(repo, p)); err != nil {
			t.Fatalf("archive deleted the shared target %s: %v", p, err)
		}
	}
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (r *setupRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.all)
}

func (r *setupRecorder) lastStatus(wsID string) protocol.WorkspaceSetupStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last[wsID].Status
}

func TestProjectUpdateNamesUnlinkedSharedPaths(t *testing.T) {
	cl, repo := arenaDaemon(t)
	writeTestFile(t, filepath.Join(repo, ".gitignore"), "cache/\n")
	writeTestFile(t, filepath.Join(repo, "cache", "x"), "x")
	writeTestFile(t, filepath.Join(repo, "trk", "x"), "x")
	lifecycleGit(t, repo, "add", ".")
	lifecycleGit(t, repo, "commit", "-q", "-m", "Add")
	proj, err := cl.CreateProject(t.Context(), protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	proj.SharedPaths = []string{"cache", "trk", "gone"}
	saved, err := cl.UpdateProject(t.Context(), proj)
	want := []protocol.WorktreeSharedDirectory{{Path: "trk", Reason: protocol.SharedDirSkipNotIgnored}, {Path: "gone", Reason: protocol.SharedDirSkipMissing}}
	if err != nil || saved.ID != proj.ID || !slices.Equal(saved.UnlinkedPaths, want) {
		t.Fatalf("saved = %+v %v, want unlinked %+v", saved, err, want)
	}
}
