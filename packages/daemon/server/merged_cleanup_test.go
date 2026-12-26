//go:build !js

package server

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// mergeBench is a daemon on a clone of a repository whose pull requests the test opens and merges, as the forge does: the merge is a squash, and it deletes the branch there.
type mergeBench struct {
	t      *testing.T
	d      *Daemon
	cl     *client.Client
	repo   string
	forge  string
	pulls  string
	events <-chan protocol.HookEvent
	n      int
}

func newMergeBench(t *testing.T) *mergeBench {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	isolateGit(t)
	root := t.TempDir()
	b := &mergeBench{t: t, repo: filepath.Join(root, "repo"), forge: filepath.Join(root, "forge"), pulls: filepath.Join(root, "pulls")}
	origin, bin := filepath.Join(root, "origin.git"), filepath.Join(root, "bin")
	for _, dir := range []string{b.pulls, bin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := `#!/bin/sh
[ "$1 $2" = "pr view" ] || exit 1
file="` + b.pulls + `/$(git rev-parse --abbrev-ref HEAD | tr / _)"
[ -e "$file" ] || { echo "no pull requests found for branch" >&2; exit 1; }
cat "$file"
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	seed := seedCheckoutRepo(t)
	gitCmd(t, root, "clone", "--quiet", "--bare", seed, origin)
	gitCmd(t, root, "clone", "--quiet", origin, b.repo)
	gitCmd(t, root, "clone", "--quiet", origin, b.forge)

	url, events := hookReceiver(t)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("auto_archive_on_merge: false\nevent_webhook:\n  url: "+url+"\n  events: [worktree.cleanup]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", ChangeRequestPollInterval: 50 * time.Millisecond, GCBuildCaches: []string{}, GCDiskFree: func(string) uint64 { return 100 << 30 }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	b.d, b.events = d, events
	b.cl = dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	return b
}

func (b *mergeBench) commit(dir, file string) {
	b.t.Helper()
	writeFile(b.t, dir, file, file+"\n")
	gitCmd(b.t, dir, "add", ".")
	gitCmd(b.t, dir, "commit", "--quiet", "-m", "feat: "+file)
}

func (b *mergeBench) pull(branch, state, sha string) string {
	b.t.Helper()
	url := fmt.Sprintf("https://github.com/acme/app/pull/%d", b.n)
	body := fmt.Sprintf(`{"number":%d,"title":"t","state":%q,"url":%q,"headRefName":%q,"headRefOid":%q,"baseRefName":"main"}`, b.n, state, url, branch, sha)
	// gh may read it at any time.
	file := filepath.Join(b.pulls, strings.ReplaceAll(branch, "/", "_"))
	if err := os.WriteFile(file+".new", []byte(body), 0o600); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Rename(file+".new", file); err != nil {
		b.t.Fatal(err)
	}
	return url
}

// open makes a worktree with a pushed commit and an open pull request that the daemon has seen.
func (b *mergeBench) open(branch string) (protocol.Workspace, func() string) {
	b.t.Helper()
	b.n++
	resp, err := b.cl.CreateWorkspace(b.t.Context(), protocol.CreateWorkspaceRequest{Cwd: b.repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
	if err != nil {
		b.t.Fatal(err)
	}
	ws := resp.Workspace
	waitSetupDone(b.t, b.d, ws.ID)
	b.commit(ws.Cwd, filepath.Base(branch)+".txt")
	b.commit(ws.Cwd, filepath.Base(branch)+"-2.txt")
	gitCmd(b.t, ws.Cwd, "push", "--quiet", "-u", "origin", branch)
	sha, n := strings.TrimSpace(gitCmd(b.t, ws.Cwd, "rev-parse", "HEAD")), b.n
	b.pull(branch, "OPEN", sha)
	waitFor(b.t, 20*time.Second, "the pull request to be seen", func() bool {
		pr := cleanupStoredPR(b.now(ws.ID))
		return pr != nil && pr.State == "open"
	})
	return ws, func() string {
		b.t.Helper()
		gitCmd(b.t, b.forge, "pull", "--quiet", "origin", "main")
		gitCmd(b.t, b.forge, "fetch", "--quiet", "origin", branch)
		gitCmd(b.t, b.forge, "merge", "--quiet", "--squash", sha)
		gitCmd(b.t, b.forge, "commit", "--quiet", "-m", "squash "+branch)
		gitCmd(b.t, b.forge, "push", "--quiet", "origin", "main")
		gitCmd(b.t, b.forge, "push", "--quiet", "origin", "--delete", branch)
		b.n = n
		return b.pull(branch, "MERGED", sha)
	}
}

func (b *mergeBench) now(id string) protocol.Workspace {
	b.t.Helper()
	ws, ok, err := b.d.store.GetWorkspace(id)
	if err != nil || !ok {
		b.t.Fatalf("workspace %s: %v", id, err)
	}
	return ws
}

func (b *mergeBench) gone(ws protocol.Workspace) {
	b.t.Helper()
	if isDir(ws.Cwd) || !b.now(ws.ID).Archived {
		b.t.Errorf("%s: worktree there %v, archived %v", ws.Branch, isDir(ws.Cwd), b.now(ws.ID).Archived)
	}
	if out := gitCmd(b.t, b.repo, "branch", "--list", ws.Branch); out != "" {
		b.t.Errorf("the branch %s is still there", ws.Branch)
	}
}

func (b *mergeBench) event(what string, ws protocol.Workspace) protocol.HookCleanup {
	b.t.Helper()
	return *nextControlEvent(b.t, b.events, what, func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookWorktreeCleanup && ev.Cleanup != nil && ev.Cleanup.WorkspaceID == ws.ID
	}).Cleanup
}

// Merging a pull request is all it takes for the worktree, its branch and its session to go. The config is one from before this was the default.
func TestMergeRemovesTheWorktree(t *testing.T) {
	b := newMergeBench(t)
	ws, merge := b.open("feat/clean")
	res, err := b.cl.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	url := merge()
	ev := b.event("the removal", ws)
	if ev.Outcome != protocol.CleanupRemoved || ev.PullRequest != url || ev.FreedBytes == 0 || ev.BranchKept != "" {
		t.Errorf("event = %+v", ev)
	}
	b.gone(ws)
	if s, ok := b.d.sessions.Get(res.ID); !ok || !s.Archived {
		t.Errorf("session = %+v, want it archived", s)
	}
	if kept := b.d.gcStatus().MergedKept; len(kept) != 0 {
		t.Errorf("kept = %+v", kept)
	}
}

// Work that the merge does not have keeps the worktree, with one event that says why, and the worktree goes once the work is dealt with.
func TestMergeKeepsWorkAndSaysWhy(t *testing.T) {
	b := newMergeBench(t)
	dirty, mergeDirty := b.open("feat/dirty")
	ahead, mergeAhead := b.open("feat/ahead")
	writeFile(t, dirty.Cwd, "notes.txt", "not committed\n")
	b.commit(ahead.Cwd, "follow-up.txt")
	stays := func(ws protocol.Workspace, cause protocol.WorkspaceCleanupKeepCause) {
		t.Helper()
		if ev := b.event("why it stays", ws); ev.Outcome != protocol.CleanupKept || ev.Keep != cause || ev.Why == "" {
			t.Errorf("%s: event = %+v, want %s", ws.Branch, ev, cause)
		}
		for _, k := range b.d.gcStatus().MergedKept {
			if k.WorkspaceID == ws.ID && k.Keep == cause && k.PullRequest != "" {
				return
			}
		}
		t.Errorf("status = %+v, want %s because of %s", b.d.gcStatus().MergedKept, ws.Branch, cause)
	}
	mergeDirty()
	stays(dirty, protocol.KeepUncommitted)
	mergeAhead()
	stays(ahead, protocol.KeepUnpushed)
	// On the remote it is safe, but no merge has it.
	gitCmd(t, ahead.Cwd, "push", "--quiet", "origin", "feat/ahead")
	b.d.retryMergedWorktrees(t.Context())
	stays(ahead, protocol.KeepUnmerged)
	for _, path := range []string{filepath.Join(dirty.Cwd, "notes.txt"), filepath.Join(ahead.Cwd, "follow-up.txt")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("work is gone: %v", err)
		}
	}

	// The user deals with it.
	if err := os.Remove(filepath.Join(dirty.Cwd, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	b.d.retryMergedWorktrees(t.Context())
	if !isDir(dirty.Cwd) {
		t.Fatal("a worktree that was used just now is gone")
	}
	backdateWorkspace(t, b.d, dirty.ID, 1)
	b.d.retryMergedWorktrees(t.Context())
	b.gone(dirty)
	if ev := b.event("the removal", dirty); ev.Outcome != protocol.CleanupRemoved {
		t.Errorf("event = %+v; the same cause must not be reported twice", ev)
	}
}

// Garbage collection finds what no event told of: a pull request that was merged after its workspace was archived.
func TestGarbageCollectionSweepsMergedWorktrees(t *testing.T) {
	b := newMergeBench(t)
	ws, merge := b.open("feat/archived")
	if _, err := b.cl.ArchiveWorkspace(t.Context(), ws.ID, false, false); err != nil {
		t.Fatal(err)
	}
	old := backdateWorkspace(t, b.d, ws.ID, 1)
	old.ArchivedAt = &old.CreatedAt
	if _, err := b.d.store.SaveWorkspace(old); err != nil {
		t.Fatal(err)
	}
	sweep := func(dryRun bool) protocol.GCReport {
		t.Helper()
		rep, err := b.cl.CollectGarbage(t.Context(), dryRun)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	if rep := sweep(false); len(gcPaths(rep.Items)[protocol.GCWorktree]) != 0 || !isDir(ws.Cwd) {
		t.Fatalf("before the merge: %+v", rep)
	}
	merge()
	if rep := sweep(true); len(gcPaths(rep.Items)[protocol.GCWorktree]) != 1 || !isDir(ws.Cwd) {
		t.Fatalf("dry run: %+v", rep)
	}
	if rep := sweep(false); len(gcPaths(rep.Items)[protocol.GCWorktree]) != 1 {
		t.Fatalf("report: %+v", rep)
	}
	b.gone(ws)
}

// The quota that gh uses is shared with every tool of the user. While it is used up, the watch of the repository still tells of a merge, although nobody subscribed to its events.
func TestMergeIsSeenWithoutTheQuotaOfGh(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	isolateGit(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho 'GraphQL: API rate limit already exceeded' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	gh := githubtest.New(t)
	h := startOnGitHub(t, gh, t.TempDir(), "listen_addr: 127.0.0.1:0\n")
	h.signIn(t, t.Context(), gh)
	repo := seedCheckoutRepo(t)
	resp, err := h.cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: repo, Title: "x", CreateWorktree: true, BranchName: "feat/x", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	ws := resp.Workspace
	waitSetupDone(t, h.Daemon, ws.ID)
	writeFile(t, ws.Cwd, "x.txt", "x\n")
	gitCmd(t, ws.Cwd, "add", ".")
	gitCmd(t, ws.Cwd, "commit", "--quiet", "-m", "feat: x")
	proj, ok, err := h.store.GetProject(ws.ProjectID)
	if err != nil || !ok {
		t.Fatalf("project: %v", err)
	}
	proj.RemoteURL = "git@github.com:acme/app.git"
	if _, err := h.store.SaveProject(proj); err != nil {
		t.Fatal(err)
	}
	pull := appPull(7, "feat/x", "open")
	pull.SHA = strings.TrimSpace(gitCmd(t, ws.Cwd, "rev-parse", "HEAD"))
	gh.SetPull(pull)
	waitFor(t, 20*time.Second, "the repository to be read", func() bool {
		repos := h.pulls.watcher.Repositories()
		return len(repos) == 1 && repos[0].ReadAt != nil
	})
	if !isDir(ws.Cwd) {
		t.Fatal("the worktree went before the merge")
	}
	pull.State = "merged"
	gh.SetPull(pull)
	waitFor(t, 30*time.Second, "the worktree to go", func() bool { return !isDir(ws.Cwd) })
	waitFor(t, 10*time.Second, "the branch to go", func() bool { return gitCmd(t, repo, "branch", "--list", "feat/x") == "" })
}
