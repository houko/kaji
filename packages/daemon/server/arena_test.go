//go:build !js

package server_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func arenaDaemon(t *testing.T) (*client.Client, string) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	lifecycleGit(t, repo, "init", "-q", "-b", "main")
	lifecycleGit(t, repo, "commit", "-q", "--allow-empty", "-m", "Start")
	return cl, repo
}

func arenaRequest(cwd string, providers ...string) protocol.ArenaLaunchRequest {
	req := protocol.ArenaLaunchRequest{Prompt: "hello", Cwd: cwd, IdempotencyKey: "arena-key"}
	for _, p := range providers {
		req.Slots = append(req.Slots, protocol.ArenaSlot{Provider: p})
	}
	return req
}

func launchArena(t *testing.T, cl *client.Client, req protocol.ArenaLaunchRequest) []protocol.Workspace {
	t.Helper()
	res, err := cl.LaunchArena(t.Context(), req)
	if err != nil || len(res.Failures) > 0 || len(res.Lanes) != len(req.Slots) {
		t.Fatalf("launch: %v, failures %+v, %d lanes", err, res.Failures, len(res.Lanes))
	}
	var lanes []protocol.Workspace
	for _, l := range res.Lanes {
		if l.Workspace.Kind != protocol.WorkspaceKindWorktree || l.Session == nil {
			t.Fatalf("lane %+v has no worktree or session", l)
		}
		lanes = append(lanes, l.Workspace)
	}
	return lanes
}

func commitFile(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lifecycleGit(t, dir, "add", name)
	lifecycleGit(t, dir, "commit", "-q", "-m", "Add "+name)
}

func TestArenaNeedsAWorktreeForEachLane(t *testing.T) {
	cl, repo := arenaDaemon(t)
	plain := t.TempDir()
	for _, dir := range []string{plain, filepath.Join(plain, "nosuch")} {
		if _, err := cl.LaunchArena(t.Context(), arenaRequest(dir, "demo", "demo")); err == nil || !strings.Contains(err.Error(), "not a Git repository") {
			t.Fatalf("launch in %s: %v", dir, err)
		}
	}
	base, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: plain})
	if err != nil {
		t.Fatal(err)
	}
	req := arenaRequest("", "demo", "demo")
	req.BaseWorkspaceID = base.Workspace.ID
	if _, err := cl.LaunchArena(t.Context(), req); err == nil || !strings.Contains(err.Error(), "not a Git repository") {
		t.Fatalf("launch from a workspace outside a repository: %v", err)
	}
	if list, err := cl.ListWorkspaces(t.Context(), true); err != nil || len(list) != 1 {
		t.Fatalf("a refused launch left %+v, %v", list, err)
	}

	// The project was added before it became a repository.
	lifecycleGit(t, plain, "init", "-q", "-b", "main")
	lifecycleGit(t, plain, "commit", "-q", "--allow-empty", "-m", "Start")
	if lanes := launchArena(t, cl, req); lanes[0].Cwd == lanes[1].Cwd {
		t.Fatalf("both lanes work in %s", lanes[0].Cwd)
	}
	if lanes := launchArena(t, cl, protocol.ArenaLaunchRequest{Prompt: "hello", Cwd: repo, Slots: req.Slots}); lanes[0].Cwd == lanes[1].Cwd {
		t.Fatalf("both lanes work in %s", lanes[0].Cwd)
	}
}

func TestArenaRerunStartsTheFailedLanes(t *testing.T) {
	cl, repo := arenaDaemon(t)
	if _, err := cl.LaunchArena(t.Context(), arenaRequest(repo, "demo", "nosuch")); err == nil || !strings.Contains(err.Error(), `lane 2: unknown provider "nosuch"`) {
		t.Fatalf("launch with an unknown provider: %v", err)
	}
	if list, err := cl.ListWorkspaces(t.Context(), true); err != nil || len(list) != 0 {
		t.Fatalf("an unknown provider left %+v, %v", list, err)
	}

	req := arenaRequest(repo, "demo", "demo")
	req.BaseBranch = "later"
	res, err := cl.LaunchArena(t.Context(), req)
	if err != nil || len(res.Failures) != 2 {
		t.Fatalf("launch from a missing branch: %v, %+v", err, res)
	}
	lifecycleGit(t, repo, "branch", "later")
	launchArena(t, cl, req)
}

func TestArenaRerunAfterAFailingCheckoutHook(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell hook")
	}
	cl, repo := arenaDaemon(t)
	hooks := t.TempDir()
	lifecycleGit(t, repo, "config", "core.hooksPath", hooks)
	hook := filepath.Join(hooks, "post-checkout")
	writeHook := func(body string) {
		t.Helper()
		if err := os.WriteFile(hook, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	worktrees := func() int {
		t.Helper()
		list, err := cl.ListWorktrees(t.Context(), repo)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}

	writeHook("echo hook says no >&2\nexit 1\n")
	req := arenaRequest(repo, "demo", "demo")
	res, err := cl.LaunchArena(t.Context(), req)
	if err != nil || len(res.Failures) != 2 || !strings.Contains(res.Failures[0].Error, "hook says no") || res.Failures[0].Final {
		t.Fatalf("launch with a failing hook: %v, %+v", err, res)
	}
	if n := worktrees(); n != 1 {
		t.Fatalf("%d worktrees after a failed launch", n)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	launchArena(t, cl, req)

	// A lock does not keep a failed worktree, so the key stays good.
	writeHook("git worktree lock \"$PWD\"\nexit 1\n")
	req.IdempotencyKey = "locked"
	if res, err := cl.LaunchArena(t.Context(), req); err != nil || len(res.Failures) != 2 || res.Failures[0].Final {
		t.Fatalf("launch with a hook that locks: %v, %+v", err, res)
	}
	if os.Geteuid() == 0 {
		return // Nothing keeps root from removing a file.
	}

	// A file that cannot be removed stays after the first try, and the key is spent.
	stuck := filepath.Join(hooks, "stuck")
	t.Cleanup(func() {
		dirs, _ := os.ReadFile(stuck)
		for dir := range strings.Lines(string(dirs)) {
			_ = os.Chmod(strings.TrimSpace(dir), 0o755)
		}
	})
	writeHook("mkdir keep\ntouch keep/file\nchmod 500 keep\necho \"$PWD/keep\" >> '" + stuck + "'\nexit 1\n")
	req.IdempotencyKey = "stuck"
	for range 2 {
		if res, err := cl.LaunchArena(t.Context(), req); err != nil || len(res.Failures) != 2 || !res.Failures[0].Final {
			t.Fatalf("launch that leaves a worktree: %v, %+v", err, res)
		}
	}
}

func TestArenaAdoptMergesWhatIsCheckedOut(t *testing.T) {
	cl, repo := arenaDaemon(t)
	lanes := launchArena(t, cl, arenaRequest(repo, "demo", "demo", "demo"))
	idle, moved, renamed := lanes[0], lanes[1], lanes[2]
	refused := func(id, want string) {
		t.Helper()
		if _, err := cl.AdoptArenaWinner(t.Context(), id, true); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("adopt = %v, want %q", err, want)
		}
		list, err := cl.ListWorkspaces(t.Context(), false)
		if err != nil || len(list) != len(lanes) || slices.ContainsFunc(list, func(w protocol.Workspace) bool { return w.BoardStatus == protocol.BoardDone }) {
			t.Fatalf("a refused adoption changed the lanes: %+v, %v", list, err)
		}
	}
	merged := func(ws protocol.Workspace, branch, file string, archive bool) {
		t.Helper()
		res, err := cl.AdoptArenaWinner(t.Context(), ws.ID, archive)
		if err != nil || res.MergedBranch != branch || !strings.Contains(res.Message, branch) {
			t.Fatalf("adopt = %+v, %v, want %s merged", res, err, branch)
		}
		if _, err := os.Stat(filepath.Join(repo, file)); err != nil {
			t.Fatalf("the work was not merged: %v", err)
		}
	}

	lifecycleGit(t, moved.Cwd, "switch", "-q", "-c", "feature/x")
	commitFile(t, moved.Cwd, "moved.txt")
	refused(idle.ID, "nothing to merge")

	lifecycleGit(t, moved.Cwd, "switch", "-q", "--detach")
	refused(moved.ID, "no branch checked out")
	// Work on both branches: neither may be dropped silently.
	lifecycleGit(t, moved.Cwd, "switch", "-q", moved.Branch)
	commitFile(t, moved.Cwd, "first.txt")
	lifecycleGit(t, moved.Cwd, "switch", "-q", "feature/x")
	refused(moved.ID, "lacks commits of its branch")
	lifecycleGit(t, moved.Cwd, "merge", "-q", "--no-edit", moved.Branch)

	lifecycleGit(t, renamed.Cwd, "branch", "-m", "feature/y")
	commitFile(t, renamed.Cwd, "renamed.txt")
	merged(renamed, "feature/y", "renamed.txt", false)
	merged(moved, "feature/x", "first.txt", true)
	if list, err := cl.ListWorkspaces(t.Context(), false); err != nil || len(list) != 1 || list[0].ID != moved.ID {
		t.Fatalf("workspaces after adopting = %+v, %v", list, err)
	}
}

func TestArenaAdoptAfterTheMergeSettlesTheRest(t *testing.T) {
	cl, repo := arenaDaemon(t)
	lanes := launchArena(t, cl, arenaRequest(repo, "demo", "demo", "demo"))
	winner, byHand := lanes[0], lanes[1]
	commitFile(t, winner.Cwd, "work.txt")
	if res, err := cl.AdoptArenaWinner(t.Context(), winner.ID, false); err != nil || len(res.ArchivedIDs) != 0 {
		t.Fatalf("adopt and keep the others: %+v, %v", res, err)
	}
	commitFile(t, byHand.Cwd, "other.txt")
	lifecycleGit(t, repo, "merge", "-q", "--no-edit", byHand.Branch)
	if res, err := cl.AdoptArenaWinner(t.Context(), byHand.ID, false); err != nil || res.MergedBranch != byHand.Branch || !strings.Contains(res.Message, "already merged") {
		t.Fatalf("adopt a lane merged by hand: %+v, %v", res, err)
	}
	if _, err := cl.AdoptArenaWinner(t.Context(), lanes[2].ID, true); err == nil || !strings.Contains(err.Error(), "nothing to merge") {
		t.Fatalf("adopt a lane without a commit: %v", err)
	}
	res, err := cl.AdoptArenaWinner(t.Context(), winner.ID, true)
	if err != nil || len(res.ArchivedIDs) != 2 {
		t.Fatalf("adopt again and archive the others: %+v, %v", res, err)
	}
}

// Two creations for one branch may run at once. The one that comes second must leave the worktree of the first alone.
func TestLosingCreationLeavesTheOthersWorktree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script in place of git")
	}
	cl, repo := arenaDaemon(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// The other creation gets there first just as this one runs git worktree add.
	bin := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1 $2\" = \"worktree add\" ] && mkdir '" + bin + "/first' 2>/dev/null; then '" + git + "' \"$@\" >/dev/null 2>&1; fi\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if res, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, BranchName: "feat/x"}); err == nil {
		t.Fatalf("created %+v over the other worktree", res.Workspace)
	}
	list, err := cl.ListWorktrees(t.Context(), repo)
	if err != nil || len(list) != 2 {
		t.Fatalf("worktrees = %+v, %v, want the checkout and the other creation's", list, err)
	}
	for _, w := range list {
		if _, err := os.Stat(filepath.Join(w.Path, ".git")); err != nil {
			t.Errorf("%s was emptied: %v", w.Path, err)
		}
	}
}

func TestArenaAdoptWithATagOfTheSameName(t *testing.T) {
	cl, repo := arenaDaemon(t)
	lanes := launchArena(t, cl, arenaRequest(repo, "demo", "demo"))
	lifecycleGit(t, lanes[0].Cwd, "switch", "-q", "-c", "rel-1")
	lifecycleGit(t, repo, "tag", "rel-1")
	commitFile(t, lanes[0].Cwd, "work.txt")
	res, err := cl.AdoptArenaWinner(t.Context(), lanes[0].ID, false)
	if err != nil || res.MergedBranch != "rel-1" {
		t.Fatalf("adopt = %+v, %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(repo, "work.txt")); err != nil {
		t.Fatalf("the work was not merged: %v", err)
	}
}

func TestArenaAdoptNeedsABranchInTheRepository(t *testing.T) {
	cl, repo := arenaDaemon(t)
	lanes := launchArena(t, cl, arenaRequest(repo, "demo", "demo"))
	commitFile(t, lanes[0].Cwd, "work.txt")
	lifecycleGit(t, repo, "switch", "-q", "--detach")
	if res, err := cl.AdoptArenaWinner(t.Context(), lanes[0].ID, true); err == nil || !strings.Contains(err.Error(), "no branch checked out") {
		t.Fatalf("adopt into a detached HEAD = %+v, %v", res, err)
	}
	if list, err := cl.ListWorkspaces(t.Context(), false); err != nil || len(list) != len(lanes) {
		t.Fatalf("the refused adoption left %+v, %v", list, err)
	}
	if _, err := os.Stat(filepath.Join(repo, "work.txt")); err == nil {
		t.Fatal("the work was merged into no branch")
	}

	// Merged there by hand it is in no branch either.
	lifecycleGit(t, repo, "merge", "-q", lanes[0].Branch)
	if res, err := cl.AdoptArenaWinner(t.Context(), lanes[0].ID, true); err == nil || !strings.Contains(err.Error(), "no branch checked out") {
		t.Fatalf("adopt what a detached HEAD has = %+v, %v", res, err)
	}
	lifecycleGit(t, repo, "switch", "-q", "main")
	if res, err := cl.AdoptArenaWinner(t.Context(), lanes[0].ID, true); err != nil || len(res.ArchivedIDs) != 1 {
		t.Fatalf("adopt into main = %+v, %v", res, err)
	}
}

// A lane that fast-forwards to the target has left its start without any work of its own.
func TestArenaAdoptTellsTakenOverCommitsFromWork(t *testing.T) {
	cl, repo := arenaDaemon(t)
	lane := launchArena(t, cl, arenaRequest(repo, "demo", "demo", "demo"))[0]
	commitFile(t, repo, "target.txt")
	lifecycleGit(t, lane.Cwd, "merge", "-q", "main")
	if res, err := cl.AdoptArenaWinner(t.Context(), lane.ID, true); err == nil || !strings.Contains(err.Error(), "nothing to merge") {
		t.Fatalf("adopt a lane that only took over commits: %+v, %v", res, err)
	}
	if list, err := cl.ListWorkspaces(t.Context(), false); err != nil || len(list) != 3 {
		t.Fatalf("the refused adoption left %+v, %v", list, err)
	}
	commitFile(t, lane.Cwd, "work.txt")
	lifecycleGit(t, repo, "merge", "-q", "--ff-only", lane.Branch)
	if res, err := cl.AdoptArenaWinner(t.Context(), lane.ID, true); err != nil || !strings.Contains(res.Message, "already merged") || len(res.ArchivedIDs) != 2 {
		t.Fatalf("adopt a lane merged by hand: %+v, %v", res, err)
	}
}

// What the base workspace adds to a launch may change before the rerun, which still means the same arena.
func TestArenaRerunAfterTheBaseWorkspaceChanged(t *testing.T) {
	cl, repo := arenaDaemon(t)
	req := arenaRequest(repo, "demo", "demo")
	first := launchArena(t, cl, req)
	same := func(when string) {
		t.Helper()
		for i, ws := range launchArena(t, cl, req) {
			if ws.ID != first[i].ID {
				t.Fatalf("a rerun %s started lane %d again", when, i+1)
			}
		}
	}
	base, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: repo})
	if err != nil {
		t.Fatal(err)
	}
	req.Cwd, req.BaseWorkspaceID = "", base.Workspace.ID
	same("after the folder was opened")
	if _, err := cl.RenameWorkspace(t.Context(), base.Workspace.ID, "Renamed"); err != nil {
		t.Fatal(err)
	}
	same("after a rename")

	req.Prompt = "something else"
	if res, err := cl.LaunchArena(t.Context(), req); err == nil || !strings.Contains(err.Error(), "belongs to an arena") {
		t.Fatalf("another prompt under the same key: %+v, %v", res, err)
	}
}

func TestArenaAdoptWithoutTheFolder(t *testing.T) {
	cl, repo := arenaDaemon(t)
	lane := launchArena(t, cl, arenaRequest(repo, "demo", "demo"))[0]
	commitFile(t, lane.Cwd, "work.txt")
	if err := os.RemoveAll(lane.Cwd); err != nil {
		t.Fatal(err)
	}
	if res, err := cl.AdoptArenaWinner(t.Context(), lane.ID, true); err == nil || !strings.Contains(err.Error(), "kaji workspace restore "+lane.ID) {
		t.Fatalf("adopt = %+v, %v", res, err)
	}
}
