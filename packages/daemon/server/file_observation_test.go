//go:build !js

package server

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func runGitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Kaji", "GIT_AUTHOR_EMAIL=kaji@example.com",
		"GIT_COMMITTER_NAME=Kaji", "GIT_COMMITTER_EMAIL=kaji@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	runGitCmd(t, dir, "init", "-b", "main")
	if err := os.MkdirAll(filepath.Join(dir, "src", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "deep", "a.go"), []byte("package deep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "init")
	for _, excluded := range []string{filepath.Join("ignored", "out"), filepath.Join("node_modules", "pkg")} {
		if err := os.MkdirAll(filepath.Join(dir, excluded), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type statusRecorder struct {
	mu  sync.Mutex
	got map[string][]protocol.CheckoutStatus
}

func (r *statusRecorder) record(cwd string, st protocol.CheckoutStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.got == nil {
		r.got = make(map[string][]protocol.CheckoutStatus)
	}
	r.got[cwd] = append(r.got[cwd], st)
}

func (r *statusRecorder) waitFor(t *testing.T, cwd string, pred func(protocol.CheckoutStatus) bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		for _, st := range r.got[cwd] {
			if pred(st) {
				r.mu.Unlock()
				return
			}
		}
		r.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.Fatalf("no matching status for %s; got %+v", cwd, r.got[cwd])
}

func waitForCanary(t *testing.T, w *workspaceWatcher, root string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		wr := w.roots[root]
		pending := wr == nil || !wr.ready || wr.canary != ""
		w.mu.Unlock()
		if !pending {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("watch canary never arrived")
}

func TestWorkspaceWatcherObservesNestedEdits(t *testing.T) {
	repo := initRepo(t)
	var rec statusRecorder
	w, err := newWorkspaceWatcher(git.NewService(), rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(repo)
	waitForCanary(t, w, repo)
	if w.isDegraded(repo) {
		t.Fatal("healthy repository marked degraded")
	}
	w.mu.Lock()
	_, deepWatched := w.roots[repo].dirs[filepath.Join(repo, "src", "deep")]
	w.mu.Unlock()
	if !deepWatched {
		t.Fatal("nested directory not watched")
	}

	// An edit two directories deep refreshes status.
	if err := os.WriteFile(filepath.Join(repo, "src", "deep", "a.go"), []byte("package deep\n\nvar X = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, repo, func(st protocol.CheckoutStatus) bool { return st.IsGitRepo && st.Dirty })

	// A directory created after Watch is picked up, and files inside it are observed too.
	if err := os.MkdirAll(filepath.Join(repo, "newpkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		w.mu.Lock()
		_, ok := w.roots[repo].dirs[filepath.Join(repo, "newpkg")]
		w.mu.Unlock()
		if ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("new directory never watched")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Ignored and dependency directories stay unwatched.
	w.mu.Lock()
	for dir := range w.roots[repo].dirs {
		if filepath.Base(dir) == "node_modules" || filepath.Base(dir) == "ignored" {
			t.Errorf("watched excluded dir %s", dir)
		}
	}
	w.mu.Unlock()
}

// On macOS a watch opens the files of its folder, and closing kaji.db drops the daemon's locks on it.
func TestWorkspaceWatcherLeavesTheOwnDatabaseAlone(t *testing.T) {
	if !watchCountsFiles {
		t.Skip("a watch opens no files on this system")
	}
	repo := initRepo(t)
	home := filepath.Join(repo, ".kaji")
	below := filepath.Join(home, "skills")
	if err := os.MkdirAll(below, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	w, err := newWorkspaceWatcher(git.NewService(), func(string, protocol.CheckoutStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(repo)
	waitForCanary(t, w, repo)
	w.mu.Lock()
	defer w.mu.Unlock()
	_, watched := w.roots[repo].dirs[home]
	_, rest := w.roots[repo].dirs[below]
	if watched || !rest || w.roots[repo].degraded {
		t.Fatalf("home watched = %v, the folder below it = %v, polled = %v", watched, rest, w.roots[repo].degraded)
	}
}

// A change is reported ahead of the status that announces it, so a listing asked for on that news is read fresh.
func TestWorkspaceWatcherReportsDirtyRootBeforeStatus(t *testing.T) {
	repo := initRepo(t)
	dirty := make(chan string, 64)
	statuses := make(chan int, 64)
	w, err := newWorkspaceWatcher(git.NewService(), func(string, protocol.CheckoutStatus) { statuses <- len(dirty) })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.SetOnDirty(func(root string) { dirty <- root })
	w.Watch(repo)
	waitForCanary(t, w, repo)
	if err := os.WriteFile(filepath.Join(repo, "src", "deep", "a.go"), []byte("package deep\n\nvar X = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-statuses:
		if n == 0 {
			t.Fatal("the status came before the root was reported dirty")
		}
	case <-time.After(8 * time.Second):
		t.Fatal("the edit never refreshed the status")
	}
	if root := <-dirty; root != repo {
		t.Fatalf("dirty root = %q, want %q", root, repo)
	}
}

func TestWorkspaceWatcherResolvesLinkedWorktreeGitDir(t *testing.T) {
	repo := initRepo(t)
	wt := filepath.Join(t.TempDir(), "linked")
	runGitCmd(t, repo, "worktree", "add", "-b", "feature", wt)
	if resolved, err := filepath.EvalSymlinks(wt); err == nil {
		wt = resolved
	}

	gitDir, commonDir := resolveGitDirs(wt)
	if filepath.Base(filepath.Dir(gitDir)) != "worktrees" || commonDir != filepath.Join(repo, ".git") {
		t.Fatalf("resolveGitDirs = %q, %q", gitDir, commonDir)
	}

	var rec statusRecorder
	w, err := newWorkspaceWatcher(git.NewService(), rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(wt)
	waitForCanary(t, w, wt)
	w.mu.Lock()
	_, gitDirWatched := w.roots[wt].dirs[gitDir]
	_, refsWatched := w.roots[wt].dirs[filepath.Join(commonDir, "refs", "heads")]
	w.mu.Unlock()
	if !gitDirWatched || !refsWatched {
		t.Fatalf("linked worktree metadata not watched: gitDir=%v refs=%v", gitDirWatched, refsWatched)
	}

	// Staging in the linked worktree rewrites its own index under the worktree gitdir and must refresh status.
	if err := os.WriteFile(filepath.Join(wt, "staged.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, wt, "add", "staged.txt")
	rec.waitFor(t, wt, func(st protocol.CheckoutStatus) bool { return st.Branch == "feature" && st.Dirty })
}

func TestDirectoryChangesCursor(t *testing.T) {
	ds := newDirectorySync()
	projects := []protocol.Project{{ID: "p1", Name: "one"}}
	workspaces := []protocol.Workspace{{ID: "w1", Title: "a"}, {ID: "w2", Title: "b"}}
	sessions := []protocol.SessionSnapshot{{ID: "a1", Title: "session"}}

	first := ds.read(nil, projects, workspaces, sessions)
	if first.Mode != protocol.DirectoryModeSnapshot || first.Reason != protocol.DirectorySnapshotNoCursor || len(first.Workspaces) != 2 || first.Cursor.Epoch == "" {
		t.Fatalf("first read = %+v", first)
	}

	// Nothing changed: an empty delta at the same cursor.
	same := ds.read(&first.Cursor, projects, workspaces, sessions)
	if same.Mode != protocol.DirectoryModeChanges || len(same.Projects)+len(same.Workspaces)+len(same.Sessions) != 0 || same.Cursor.Seq != first.Cursor.Seq {
		t.Fatalf("unchanged read = %+v", same)
	}

	// One rename and one removal travel as a delta.
	workspaces = []protocol.Workspace{{ID: "w1", Title: "renamed"}}
	delta := ds.read(&first.Cursor, projects, workspaces, sessions)
	if delta.Mode != protocol.DirectoryModeChanges || len(delta.Workspaces) != 1 || delta.Workspaces[0].Title != "renamed" || len(delta.RemovedWorkspaces) != 1 || delta.RemovedWorkspaces[0] != "w2" || len(delta.Projects) != 0 {
		t.Fatalf("delta = %+v", delta)
	}

	// A cursor from another daemon run, or from the future, gets a snapshot.
	if r := ds.read(&protocol.DirectoryCursor{Epoch: "other", Seq: 1}, projects, workspaces, sessions); r.Mode != protocol.DirectoryModeSnapshot || r.Reason != protocol.DirectorySnapshotEpochChanged {
		t.Fatalf("other epoch = %+v", r)
	}
	if r := ds.read(&protocol.DirectoryCursor{Epoch: first.Cursor.Epoch, Seq: 9999}, projects, workspaces, sessions); r.Reason != protocol.DirectorySnapshotCursorExpired {
		t.Fatalf("future cursor = %+v", r)
	}

	// Checkout status never leaks into synced workspaces.
	st := protocol.CheckoutStatus{IsGitRepo: true}
	withStatus := []protocol.Workspace{{ID: "w1", Title: "renamed", CheckoutStatus: &st}}
	if r := ds.read(&delta.Cursor, projects, withStatus, sessions); len(r.Workspaces) != 0 {
		t.Fatalf("checkout status counted as a change: %+v", r)
	}
}

// Git has nothing new to say about a folder without a repository, an ignored file or a change that was undone, and the file tree still has to follow them.
func TestWorkspaceWatcherReportsEntriesGitDoesNot(t *testing.T) {
	plain := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(plain); err == nil {
		plain = resolved
	}
	repo := initRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte("*.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, root := range map[string]string{"no repository": plain, "ignored file": repo} {
		t.Run(name, func(t *testing.T) {
			reports := make(chan struct{}, 64)
			w, err := newWorkspaceWatcher(git.NewService(), func(string, protocol.CheckoutStatus) { reports <- struct{}{} })
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			w.Watch(root)
			waitForCanary(t, w, root)
			file := filepath.Join(root, "build.log")
			next := func(what string) {
				t.Helper()
				select {
				case <-reports:
				case <-time.After(8 * time.Second):
					t.Fatalf("%s was not reported", what)
				}
			}
			// Once the watches are installed the status is read, whatever happened meanwhile.
			next("the status at the start")
			if err := os.WriteFile(file, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			next("a new file")
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			next("a removed file")

			// Git's own files coming and going is nothing to report.
			if root == repo {
				if err := os.WriteFile(filepath.Join(repo, ".git", "note"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
				select {
				case <-reports:
					t.Fatal("a file of Git was reported as an entry of the workspace")
				case <-time.After(2 * time.Second):
				}
			}
		})
	}
}

func TestWorkspaceWatcherReadsAgainWhatChangedMeanwhile(t *testing.T) {
	repo := initRepo(t)
	entered, release := make(chan protocol.CheckoutStatus, 8), make(chan struct{})
	w, err := newWorkspaceWatcher(git.NewService(), func(_ string, st protocol.CheckoutStatus) {
		entered <- st
		<-release
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(repo)
	waitForCanary(t, w, repo)
	select {
	case <-entered:
	case <-time.After(8 * time.Second):
		t.Fatal("the status at the start was not reported")
	}
	// The edit settles while that report is still being handled.
	if err := os.WriteFile(filepath.Join(repo, "src", "deep", "a.go"), []byte("package deep\n\nvar X = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * watchDebounce)
	close(release)
	select {
	case st := <-entered:
		if !st.Dirty {
			t.Fatal("the edit is not in the second report")
		}
	case <-time.After(8 * time.Second):
		t.Fatal("the edit made during the first report was lost")
	}
}

// Every file of a watched folder takes a descriptor on macOS, and without any left the daemon takes no connection. Roots that do not fit together give their watches up, so the others are watched as a whole.
func TestWorkspaceWatcherSharesOneBudget(t *testing.T) {
	const dirs, perDir, count = 10, 5, 5
	var roots []string
	for range count {
		root := t.TempDir()
		for i := range dirs {
			dir := filepath.Join(root, fmt.Sprintf("dir-%d", i))
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for j := range perDir {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%d", j)), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		roots = append(roots, root)
	}
	cost := 1 + dirs
	if watchCountsFiles {
		cost += dirs * perDir
	}
	w, err := newWorkspaceWatcher(git.NewService(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.budget = 2*cost + cost/2
	openFiles := func() int {
		list, _ := os.ReadDir("/dev/fd")
		return len(list)
	}
	before := openFiles()
	for _, root := range roots {
		w.Watch(root)
	}
	for _, root := range roots {
		waitForCanary(t, w, root)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	whole := 0
	for _, wr := range w.roots {
		switch {
		case !wr.degraded && len(wr.dirs) == 1+dirs:
			whole++
		case !wr.degraded || len(wr.dirs) != 0 || wr.entries != 0:
			t.Errorf("a root that does not fit: degraded %v with %d folders and %d entries", wr.degraded, len(wr.dirs), wr.entries)
		}
	}
	if whole != 2 || w.used != 2*cost {
		t.Errorf("%d roots are watched with %d entries, want 2 with %d", whole, w.used, 2*cost)
	}
	if open := openFiles() - before; watchCountsFiles && open > 2*cost+10 {
		t.Errorf("%d files are open, want about %d", open, 2*cost)
	}
}
