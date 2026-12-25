//go:build !js

package server_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func lifecycleGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Kaji Test", "GIT_AUTHOR_EMAIL=test@kaji.dev", "GIT_COMMITTER_NAME=Kaji Test", "GIT_COMMITTER_EMAIL=test@kaji.dev")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

// lifecycleRepo commits a paseo.json whose setup writes the runtime env into the worktree and whose teardown leaves a marker in markerDir.
func lifecycleRepo(t *testing.T, markerDir string) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "shop")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{
  "worktree": {
    "setup": ["echo installing", "printf '%s|%s|%s' \"$PASEO_BRANCH_NAME\" \"$PASEO_SOURCE_CHECKOUT_PATH\" \"$KAJI_WORKTREE_PORT\" > setup-env.txt"],
    "teardown": "echo torn-down > ` + filepath.Join(markerDir, "teardown.txt") + `",
    "teardownTimeoutMs": 5000
  },
  "scripts": {
    "api": {"type": "service", "command": "printf '%s %s %s' \"$PASEO_PORT\" \"$PASEO_SERVICE_WEB_PORT\" \"$HOST\" > api-env.txt"},
    "web": {"type": "service", "command": "sleep 30"}
  }
}
`
	if err := os.WriteFile(filepath.Join(repo, "paseo.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	lifecycleGit(t, repo, "init", "-b", "main")
	lifecycleGit(t, repo, "add", ".")
	lifecycleGit(t, repo, "commit", "-m", "initial")
	return repo
}

type setupRecorder struct {
	mu   sync.Mutex
	last map[string]protocol.WorkspaceSetupProgress
	all  []protocol.WorkspaceSetupProgress
}

func (r *setupRecorder) record(ev protocol.WorkspaceSetupProgress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last == nil {
		r.last = make(map[string]protocol.WorkspaceSetupProgress)
	}
	r.last[ev.WorkspaceID] = ev
	r.all = append(r.all, ev)
}

func (r *setupRecorder) waitStatus(t *testing.T, wsID string, want protocol.WorkspaceSetupStatus) protocol.WorkspaceSetupProgress {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		ev, ok := r.last[wsID]
		r.mu.Unlock()
		if ok && ev.Status == want {
			return ev
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.Fatalf("workspace %s never reached setup status %q; last=%+v", wsID, want, r.last[wsID])
	return protocol.WorkspaceSetupProgress{}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestWorktreeLifecycleSetupGateTeardownAndRestore(t *testing.T) {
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

	markerDir := t.TempDir()
	repo := lifecycleRepo(t, markerDir)
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, CreateWorktree: true, BranchName: "feat/cart"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace
	if ws.Kind != protocol.WorkspaceKindWorktree || ws.WorktreePort == 0 {
		t.Fatalf("expected worktree workspace with a port, got %+v", ws)
	}

	// 1. Repository commands are blocked until allowed for the project.
	if !ws.SetupBlocked {
		t.Fatalf("expected repository setup to be blocked on first use")
	}
	blocked := rec.waitStatus(t, ws.ID, protocol.SetupBlocked)
	if len(blocked.PendingCommands) != 3 || blocked.PendingCommands[0] != "echo installing" {
		t.Fatalf("expected setup and teardown commands pending approval, got %v", blocked.PendingCommands)
	}
	status, err := cl.WorkspaceSetupStatus(ctx, ws.ID)
	if err != nil || status.Snapshot == nil || status.Snapshot.Status != protocol.SetupBlocked {
		t.Fatalf("expected blocked status snapshot, got %+v err=%v", status, err)
	}
	if _, err := os.Stat(filepath.Join(ws.Cwd, "setup-env.txt")); err == nil {
		t.Fatal("blocked setup must not run")
	}

	// 2. Allow + run streams per-command progress and exports the runtime env.
	run, err := cl.RunWorkspaceSetup(ctx, ws.ID)
	if err != nil || !run.Started || !run.Allowed {
		t.Fatalf("expected setup to be allowed and started, got %+v err=%v", run, err)
	}
	done := rec.waitStatus(t, ws.ID, protocol.SetupCompleted)
	if len(done.Detail.Commands) != 2 || done.Detail.Commands[0].Status != protocol.SetupCommandCompleted || !strings.Contains(done.Detail.Commands[0].Log, "installing") {
		t.Fatalf("unexpected setup detail: %+v", done.Detail)
	}
	envOut, err := os.ReadFile(filepath.Join(ws.Cwd, "setup-env.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if parts := strings.Split(string(envOut), "|"); len(parts) != 3 || parts[0] != "feat/cart" || parts[1] != repo || parts[2] == "" {
		t.Fatalf("unexpected setup runtime env %q", envOut)
	}
	// The runtime env reaches processes but stays out of the user-editable workspace env.
	if envResp, err := cl.GetWorkspaceEnv(ctx, ws.ID); err != nil || envResp.Env["PASEO_WORKTREE_PATH"] != "" {
		t.Fatalf("workspace env editor must not list runtime env: %+v err=%v", envResp, err)
	}
	projects, _ := cl.ListProjects(ctx)
	for _, p := range projects {
		if p.ID == proj.ID && len(p.AllowedSetupHashes) != 1 {
			t.Fatalf("expected the command set to be allowed for the project, got %v", p.AllowedSetupHashes)
		}
	}

	// 3. A second worktree with the same commands runs setup without approval.
	second, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, CreateWorktree: true, BranchName: "feat/search"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Workspace.SetupBlocked {
		t.Fatal("allowed command set must not block again")
	}
	rec.waitStatus(t, second.Workspace.ID, protocol.SetupCompleted)

	// 4. Service scripts get planned peer ports and HOST.
	if _, err := cl.StartScript(ctx, ws.ID, ws.Cwd, "api"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "service env file", func() bool {
		b, err := os.ReadFile(filepath.Join(ws.Cwd, "api-env.txt"))
		f := strings.Fields(string(b))
		return err == nil && len(f) == 3 && f[0] != f[1] && f[2] == "127.0.0.1"
	})

	// 5. Archive takes down sessions, runs teardown and removes the worktree in the background.
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	archived, err := cl.ArchiveWorkspace(ctx, ws.ID, true, true)
	if err != nil || !archived.Archived || len(archived.ArchivedSessionIDs) != 1 || archived.ArchivedSessionIDs[0] != ag.ID {
		t.Fatalf("expected archived workspace with its session recorded, got %+v err=%v", archived, err)
	}
	waitFor(t, "worktree removal", func() bool {
		_, err := os.Stat(ws.Cwd)
		return os.IsNotExist(err)
	})
	if b, err := os.ReadFile(filepath.Join(markerDir, "teardown.txt")); err != nil || !strings.Contains(string(b), "torn-down") {
		t.Fatalf("expected teardown to run before removal: %q %v", b, err)
	}
	sessions, _ := cl.ListSessions(ctx, ws.ID, true)
	for _, a := range sessions {
		if a.ID == ag.ID && !a.Archived {
			t.Fatal("expected workspace session to be archived")
		}
	}

	// 6. Recovery inspect offers restore; undo recreates the worktree on its branch and unarchives the session.
	st, err := cl.InspectWorkspaceRecovery(ctx, ws.ID)
	if err != nil || st.Kind != protocol.RecoveryKindRecoverable || st.Action != protocol.RecoveryRestore || st.Branch != "feat/cart" {
		t.Fatalf("expected restore recovery, got %+v err=%v", st, err)
	}
	restored, err := cl.UndoArchiveWorkspace(ctx, ws.ID)
	if err != nil || restored.Archived {
		t.Fatalf("undo failed: %+v err=%v", restored, err)
	}
	if _, err := os.Stat(filepath.Join(ws.Cwd, "paseo.json")); err != nil {
		t.Fatalf("expected worktree recreated: %v", err)
	}
	sessions, _ = cl.ListSessions(ctx, ws.ID, false)
	if len(sessions) != 1 || sessions[0].ID != ag.ID {
		t.Fatalf("expected the archived session restored, got %+v", sessions)
	}

	// 7. A worktree deleted outside Kaji is recoverable via workspace.recovery.restore.
	if err := os.RemoveAll(second.Workspace.Cwd); err != nil {
		t.Fatal(err)
	}
	st, _ = cl.InspectWorkspaceRecovery(ctx, second.Workspace.ID)
	if st.Kind != protocol.RecoveryKindRecoverable || st.Action != protocol.RecoveryRestore {
		t.Fatalf("expected restore for missing worktree, got %+v", st)
	}
	res, err := cl.RestoreWorkspace(ctx, second.Workspace.ID)
	if err != nil || res.Action != protocol.RecoveryRestore {
		t.Fatalf("restore failed: %+v err=%v", res, err)
	}
	if _, err := os.Stat(filepath.Join(second.Workspace.Cwd, "paseo.json")); err != nil {
		t.Fatalf("expected missing worktree recreated: %v", err)
	}
	st, _ = cl.InspectWorkspaceRecovery(ctx, second.Workspace.ID)
	if st.Kind != protocol.RecoveryKindUnavailable || st.Reason != "workspace_not_archived" {
		t.Fatalf("expected healthy workspace to report workspace_not_archived, got %+v", st)
	}
}

func TestWorktreeSetupFailureAndProjectSetupFallback(t *testing.T) {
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

	repo := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("plain\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lifecycleGit(t, repo, "init", "-b", "main")
	lifecycleGit(t, repo, "add", ".")
	lifecycleGit(t, repo, "commit", "-m", "initial")

	// Project-level setup typed in Kaji is trusted and runs without approval; a failing command reports failed with its output.
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, WorktreeSetup: "echo boom >&2; exit 3"})
	if err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, CreateWorktree: true, BranchName: "feat/fail"})
	if err != nil {
		t.Fatal(err)
	}
	failed := rec.waitStatus(t, created.Workspace.ID, protocol.SetupFailed)
	cmds := failed.Detail.Commands
	if len(cmds) != 1 || cmds[0].Status != protocol.SetupCommandFailed || cmds[0].ExitCode == nil || *cmds[0].ExitCode != 3 || !strings.Contains(cmds[0].Log, "boom") {
		t.Fatalf("unexpected failed detail: %+v", failed.Detail)
	}
	if !strings.Contains(failed.Error, "echo boom") {
		t.Fatalf("expected error naming the command, got %q", failed.Error)
	}

	// Fixing the project setup and re-running succeeds.
	proj.WorktreeSetup = "echo fixed"
	if _, err := cl.UpdateProject(ctx, proj); err != nil {
		t.Fatal(err)
	}
	run, err := cl.RunWorkspaceSetup(ctx, created.Workspace.ID)
	if err != nil || !run.Started || run.Allowed {
		t.Fatalf("expected re-run to start without approval, got %+v err=%v", run, err)
	}
	ok := rec.waitStatus(t, created.Workspace.ID, protocol.SetupCompleted)
	if len(ok.Detail.Commands) != 1 || !strings.Contains(ok.Detail.Commands[0].Log, "fixed") {
		t.Fatalf("unexpected re-run detail: %+v", ok.Detail)
	}
}

func TestWorktreeSetupRerunReblocksChangedRepoCommands(t *testing.T) {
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

	repo := lifecycleRepo(t, t.TempDir())
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, CreateWorktree: true, BranchName: "feat/rerun"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace
	rec.waitStatus(t, ws.ID, protocol.SetupBlocked)
	if run, err := cl.RunWorkspaceSetup(ctx, ws.ID); err != nil || !run.Allowed || !run.Started {
		t.Fatalf("expected first run to be allowed and started, got %+v err=%v", run, err)
	}
	rec.waitStatus(t, ws.ID, protocol.SetupCompleted)

	// The worktree's paseo.json changes after approval: a re-run must ask again instead of running the new command.
	marker := filepath.Join(ws.Cwd, "changed.txt")
	changed := `{"worktree": {"setup": "echo changed > changed.txt"}}`
	if err := os.WriteFile(filepath.Join(ws.Cwd, "paseo.json"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	run, err := cl.RunWorkspaceSetup(ctx, ws.ID)
	if err != nil || run.Started || run.Allowed {
		t.Fatalf("expected changed commands to block the re-run, got %+v err=%v", run, err)
	}
	blocked := rec.waitStatus(t, ws.ID, protocol.SetupBlocked)
	if len(blocked.PendingCommands) != 1 || blocked.PendingCommands[0] != "echo changed > changed.txt" {
		t.Fatalf("expected the changed command pending approval, got %v", blocked.PendingCommands)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("unapproved changed command must not run")
	}

	// Approving the new command set runs it.
	run, err = cl.RunWorkspaceSetup(ctx, ws.ID)
	if err != nil || !run.Allowed || !run.Started {
		t.Fatalf("expected approval of the changed commands, got %+v err=%v", run, err)
	}
	rec.waitStatus(t, ws.ID, protocol.SetupCompleted)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected approved changed command to run: %v", err)
	}
}

// TestWorkspaceWorktreeStartsFromOriginsBase covers a local main that is behind origin: the workspace starts from what origin has and its changes hold nothing of it, while the local main stays where it was.
func TestWorkspaceWorktreeStartsFromOriginsBase(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	repo, stale, latest := staleRepo(t)
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, CreateWorktree: true, BranchName: "feat/fresh"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace
	if got := revParse(t, ws.Cwd, "HEAD"); got != latest || ws.BaseBranch != "main" {
		t.Fatalf("worktree head = %s on base %q, want origin's %s on main (local main is %s)", got, ws.BaseBranch, latest, stale)
	}
	if got := revParse(t, repo, "main"); got != stale {
		t.Fatalf("local main moved from %s to %s", stale, got)
	}
	diff, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: ws.Cwd, Mode: protocol.DiffModeBranchBase, BaseRef: ws.BaseBranch})
	if err != nil || len(diff.Files) != 0 {
		t.Fatalf("a new worktree has no changes, got %+v err=%v", diff.Files, err)
	}
}

// staleRepo is a checkout whose main is one commit behind its origin's, which it has not fetched; it returns both commits.
func staleRepo(t *testing.T) (repo, stale, latest string) {
	t.Helper()
	repo = lifecycleRepo(t, t.TempDir())
	root := filepath.Dir(repo)
	origin, other := filepath.Join(root, "origin.git"), filepath.Join(root, "other")
	lifecycleGit(t, root, "init", "-q", "--bare", "-b", "main", origin)
	lifecycleGit(t, repo, "remote", "add", "origin", origin)
	lifecycleGit(t, repo, "push", "-q", "origin", "main")
	lifecycleGit(t, root, "clone", "-q", origin, other)
	if err := os.WriteFile(filepath.Join(other, "merged.txt"), []byte("merged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lifecycleGit(t, other, "add", ".")
	lifecycleGit(t, other, "commit", "-q", "-m", "merged by a teammate")
	lifecycleGit(t, other, "push", "-q", "origin", "main")
	return repo, revParse(t, repo, "main"), revParse(t, other, "HEAD")
}

func revParse(t *testing.T, dir, rev string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "--verify", rev)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git rev-parse %s: %v", rev, err)
	}
	return strings.TrimSpace(string(out))
}
