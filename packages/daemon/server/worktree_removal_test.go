//go:build !js

package server_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// removalFixture is a worktree workspace whose repository has teardown as its worktree.teardown command, approved for the project.
type removalFixture struct {
	t       *testing.T
	ctx     context.Context
	d       *server.Daemon
	home    string
	cl      *client.Client
	repo    string
	ws      protocol.Workspace
	updates chan protocol.Workspace
}

func newRemovalFixture(t *testing.T, teardown string) *removalFixture {
	t.Helper()
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	f := &removalFixture{t: t, d: d, home: home, repo: filepath.Join(t.TempDir(), "shop"), updates: make(chan protocol.Workspace, 256)}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	f.ctx = ctx
	f.cl = client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{OnWorkspaceUpdate: func(w protocol.Workspace) { f.updates <- w }})
	if err := f.cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.cl.Close() })
	if err := os.MkdirAll(filepath.Join(f.repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"paseo.json": fmt.Sprintf(`{"worktree": {"teardown": %q}}`, teardown), "README.md": "shop\n", "docs/guide.md": "guide\n"} {
		if err := os.WriteFile(filepath.Join(f.repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lifecycleGit(t, f.repo, "init", "-b", "main")
	lifecycleGit(t, f.repo, "add", ".")
	lifecycleGit(t, f.repo, "commit", "-m", "initial")
	proj, err := f.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: f.repo})
	if err != nil {
		t.Fatal(err)
	}
	created, err := f.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, CreateWorktree: true, BranchName: "feat/cart"})
	if err != nil {
		t.Fatal(err)
	}
	f.ws = created.Workspace
	if _, err := f.cl.RunWorkspaceSetup(ctx, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *removalFixture) archive(force bool) {
	f.t.Helper()
	if _, err := f.cl.ArchiveWorkspace(f.ctx, f.ws.ID, true, force); err != nil {
		f.t.Fatal(err)
	}
}

// current is the workspace as the daemon keeps it.
func (f *removalFixture) current() protocol.Workspace {
	f.t.Helper()
	list, err := f.cl.ListWorkspaces(f.ctx, true)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, w := range list {
		if w.ID == f.ws.ID {
			return w
		}
	}
	f.t.Fatal("the workspace is gone")
	return protocol.Workspace{}
}

// failure waits for the daemon to announce a removal that failed after since and checks that it is kept.
func (f *removalFixture) failure(since time.Time) protocol.WorktreeRemovalError {
	f.t.Helper()
	timeout := time.After(15 * time.Second)
	for {
		select {
		case w := <-f.updates:
			if w.WorktreeRemovalError == nil || !w.WorktreeRemovalError.At.After(since) {
				continue
			}
			if kept := f.current().WorktreeRemovalError; kept == nil || *kept != *w.WorktreeRemovalError {
				f.t.Fatalf("announced %+v, kept %+v", w.WorktreeRemovalError, kept)
			}
			return *w.WorktreeRemovalError
		case <-timeout:
			f.t.Fatalf("no failure of the removal was announced; the workspace is %+v", f.current())
		}
	}
}

func (f *removalFixture) removed() {
	f.t.Helper()
	waitFor(f.t, "the worktree to be deleted and its failure to be forgotten", func() bool {
		_, err := os.Stat(f.ws.Cwd)
		return os.IsNotExist(err) && f.current().WorktreeRemovalError == nil
	})
}

func TestWorktreeRemovalTeardownFailureIsKeptUntilARetryWorks(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "database-stopped")
	f := newRemovalFixture(t, "test -f '"+marker+"' || { echo database still running; exit 3; }")
	f.archive(true)
	got := f.failure(time.Time{})
	if got.Partial || !got.Force || !strings.Contains(got.Message, "teardown") || !strings.Contains(got.Message, "database still running") {
		t.Fatalf("failure = %+v, want the teardown's output and nothing deleted", got)
	}
	if _, err := os.Stat(filepath.Join(f.ws.Cwd, "README.md")); err != nil {
		t.Fatalf("a failed teardown lost files: %v", err)
	}

	// The same again is a new failure, and a teardown that works ends it.
	f.archive(true)
	f.failure(got.At)
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.archive(true)
	f.removed()
}

func TestWorktreeRemovalGitRefusalDeletesNothing(t *testing.T) {
	f := newRemovalFixture(t, "true")
	if err := os.WriteFile(filepath.Join(f.ws.Cwd, "README.md"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cl.ArchiveWorkspace(f.ctx, f.ws.ID, true, false); err == nil || !strings.Contains(err.Error(), "uncommitted changes") || f.current().Archived {
		t.Fatalf("archiving uncommitted work with its worktree: %v, %+v", err, f.current())
	}
	// The app archives first and deletes the worktree once Undo is gone.
	if _, err := f.cl.ArchiveWorkspace(f.ctx, f.ws.ID, false, false); err != nil {
		t.Fatal(err)
	}
	f.archive(false)
	if got := f.failure(time.Time{}); got.Partial || got.Force || !strings.Contains(got.Message, "modified") {
		t.Fatalf("failure = %+v, want git's refusal with nothing deleted", got)
	}
	if b, err := os.ReadFile(filepath.Join(f.ws.Cwd, "README.md")); err != nil || string(b) != "edited\n" {
		t.Fatalf("a refused removal touched the worktree: %q %v", b, err)
	}
	restored, err := f.cl.UndoArchiveWorkspace(f.ctx, f.ws.ID)
	if err != nil || restored.WorktreeRemovalError != nil {
		t.Fatalf("restoring kept the failure: %+v %v", restored.WorktreeRemovalError, err)
	}
}

func TestWorktreeRemovalThatStopsHalfwayIsFinishedByARetry(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a directory whose files cannot be deleted")
	}
	runs := filepath.Join(t.TempDir(), "runs")
	f := newRemovalFixture(t, "echo run >> '"+runs+"'")
	docs := filepath.Join(f.ws.Cwd, "docs")
	if err := os.Chmod(docs, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(docs, 0o755) })
	f.archive(true)
	first := f.failure(time.Time{})
	if !first.Partial {
		t.Fatalf("failure = %+v, want it to say files may be gone", first)
	}
	f.archive(true)
	if again := f.failure(first.At); !again.Partial {
		t.Fatalf("second failure = %+v, want it to say files may be gone", again)
	}
	if err := os.Chmod(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	f.archive(true)
	f.removed()
	if b, err := os.ReadFile(runs); err != nil || string(b) != "run\n" {
		t.Fatalf("teardown runs = %q %v, want one: it cannot run again without the files", b, err)
	}
	if _, err := f.cl.UndoArchiveWorkspace(f.ctx, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(docs, "guide.md")); err != nil {
		t.Fatalf("the worktree was not checked out again: %v", err)
	}
}

// A worktree without work of its own is archived without force, and Retry asks the same way. By then git has dropped its record of the worktree and can say nothing about the files left.
func TestWorktreeRemovalThatStopsHalfwayIsFinishedWithoutForce(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a directory whose files cannot be deleted")
	}
	f := newRemovalFixture(t, "true")
	if err := os.WriteFile(filepath.Join(f.repo, ".git", "info", "exclude"), []byte("target/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.ws.Cwd, "target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "out"), []byte("built\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(target, 0o755) })
	f.archive(false)
	first := f.failure(time.Time{})
	if !first.Partial || first.Force {
		t.Fatalf("failure = %+v, want it to say files may be gone", first)
	}
	f.archive(false)
	if again := f.failure(first.At); !again.Partial {
		t.Fatalf("the retry failed with %+v", again)
	}
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	f.archive(false)
	f.removed()
}

func TestRestoreCompletesAWorktreeWhoseRemovalBrokeOff(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a directory whose files cannot be deleted")
	}
	f := newRemovalFixture(t, "true")
	docs := filepath.Join(f.ws.Cwd, "docs")
	kept := map[string]string{"guide.md": "edited\n", "mine.txt": "mine\n"}
	for name, body := range kept {
		if err := os.WriteFile(filepath.Join(docs, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(docs, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(docs, 0o755) })
	f.archive(true)
	if got := f.failure(time.Time{}); !got.Partial {
		t.Fatalf("failure = %+v, want it to say files may be gone", got)
	}
	if err := os.Chmod(docs, 0o755); err != nil {
		t.Fatal(err)
	}

	// A worktree elsewhere that took the branch is in the way, and the note about the removal stays.
	taken := filepath.Join(t.TempDir(), "taken")
	lifecycleGit(t, f.repo, "worktree", "add", taken, "feat/cart")
	if _, err := f.cl.RestoreWorkspace(f.ctx, f.ws.ID); err == nil || !strings.Contains(err.Error(), "already checked out") {
		t.Fatalf("restoring while another worktree has the branch: %v", err)
	}
	if got := f.current(); !got.Archived || got.WorktreeRemovalError == nil || !got.WorktreeRemovalError.Partial {
		t.Fatalf("a refused restore left %+v", got)
	}
	lifecycleGit(t, f.repo, "worktree", "remove", taken)

	res, err := f.cl.RestoreWorkspace(f.ctx, f.ws.ID)
	if err != nil || res.Action != protocol.RecoveryRestore || res.Workspace.Archived || res.Workspace.WorktreeRemovalError != nil {
		t.Fatalf("restore = %+v, %v", res, err)
	}
	lifecycleGit(t, f.ws.Cwd, "diff", "--quiet", "feat/cart", "--", "README.md", "paseo.json")
	for name, body := range kept {
		if b, err := os.ReadFile(filepath.Join(docs, name)); err != nil || string(b) != body {
			t.Fatalf("%s holds %q, %v", name, b, err)
		}
	}
	f.archive(true)
	f.removed()
}

func TestWorktreeRemovalOfAWorktreeAlreadyGoneIsNoFailure(t *testing.T) {
	f := newRemovalFixture(t, "exit 1")
	f.archive(true)
	f.failure(time.Time{})
	if err := os.RemoveAll(f.ws.Cwd); err != nil {
		t.Fatal(err)
	}
	f.archive(true)
	f.removed()
}

func TestWorktreeRemovalKeepsAWorktreeAnotherWorkspaceUses(t *testing.T) {
	f := newRemovalFixture(t, "exit 1")
	if _, err := f.cl.CreateWorkspace(f.ctx, protocol.CreateWorkspaceRequest{ProjectID: f.ws.ProjectID, Cwd: f.ws.Cwd, Title: "second"}); err != nil {
		t.Fatal(err)
	}
	f.archive(true)
	if got := f.current(); !got.Archived || got.WorktreeRemovalError != nil {
		t.Fatalf("a worktree still in use counts as a failure: %+v", got.WorktreeRemovalError)
	}
	if _, err := os.Stat(f.ws.Cwd); err != nil {
		t.Fatal(err)
	}
}

func TestUndoWhileTheTeardownFailsLeavesNoFailure(t *testing.T) {
	started := filepath.Join(t.TempDir(), "started")
	f := newRemovalFixture(t, "touch '"+started+"'; sleep 0.3; exit 1")
	for i := range 4 {
		_ = os.Remove(started)
		f.archive(true)
		waitFor(t, "the teardown to start", func() bool { _, err := os.Stat(started); return err == nil })
		// From well before the teardown fails to about when it does.
		time.Sleep(time.Duration(i) * 100 * time.Millisecond)
		if w, err := f.cl.UndoArchiveWorkspace(f.ctx, f.ws.ID); err != nil || w.Archived {
			t.Fatalf("undo: %+v %v", w, err)
		}
		if got := f.current(); got.Archived || got.WorktreeRemovalError != nil {
			t.Fatalf("after undo the workspace is archived=%v with %+v", got.Archived, got.WorktreeRemovalError)
		}
	}
}

func TestWorktreeRemovalADaemonStopCutsShortIsTold(t *testing.T) {
	started := filepath.Join(t.TempDir(), "started")
	f := newRemovalFixture(t, "touch '"+started+"'; sleep 50")
	f.archive(true)
	waitFor(t, "the teardown to start", func() bool { _, err := os.Stat(started); return err == nil })
	begun := time.Now()
	f.d.Close()
	if took := time.Since(begun); took > 20*time.Second {
		t.Fatalf("the daemon took %s to stop", took)
	}
	d, err := server.Start(server.Options{HomeDir: f.home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	f.cl = connectTestClient(t, f.ctx, d, client.EventHandlers{})
	got := f.current().WorktreeRemovalError
	if got == nil || got.Partial || !strings.Contains(got.Message, "stopped") {
		t.Fatalf("failure = %+v, want the stop with nothing deleted", got)
	}
	if _, err := os.Stat(filepath.Join(f.ws.Cwd, "README.md")); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveSaysThatTheWorkspaceWasRestoredMeanwhile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	started := filepath.Join(t.TempDir(), "started")
	f := newRemovalFixture(t, "touch '"+started+"'; sleep 50")
	archived := make(chan error, 1)
	go func() {
		_, err := f.cl.ArchiveWorkspaceWithWorktree(f.ctx, f.ws.ID, true)
		archived <- err
	}()
	waitFor(t, "the teardown to start", func() bool { _, err := os.Stat(started); return err == nil })
	if w, err := f.cl.UndoArchiveWorkspace(f.ctx, f.ws.ID); err != nil || w.Archived {
		t.Fatalf("undo: %+v %v", w, err)
	}
	if err := <-archived; err == nil || !strings.Contains(err.Error(), f.ws.ID+" was restored") {
		t.Fatalf("archive = %v", err)
	}
}

// A teardown may take a minute, and somebody may open the worktree again as another workspace meanwhile.
func TestWorktreeOpenedDuringTheTeardownStays(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("force=%v", force), func(t *testing.T) {
			signals := t.TempDir()
			started, finish := filepath.Join(signals, "started"), filepath.Join(signals, "finish")
			f := newRemovalFixture(t, "touch '"+started+"'; while [ ! -e '"+finish+"' ]; do sleep 0.05; done")
			archived := make(chan error, 1)
			go func() {
				_, err := f.cl.ArchiveWorkspaceWithWorktree(f.ctx, f.ws.ID, force)
				archived <- err
			}()
			waitFor(t, "the teardown to start", func() bool { _, err := os.Stat(started); return err == nil })
			if _, err := f.cl.CreateWorkspace(f.ctx, protocol.CreateWorkspaceRequest{ProjectID: f.ws.ProjectID, Cwd: f.ws.Cwd}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(finish, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := <-archived; err != nil {
				t.Errorf("archive = %v", err)
			}
			if _, err := os.Stat(filepath.Join(f.ws.Cwd, "README.md")); err != nil {
				t.Errorf("the worktree of the other workspace was deleted: %v", err)
			}
			if got := f.current(); !got.Archived || got.WorktreeRemovalError != nil {
				t.Errorf("the workspace is archived=%v with %+v", got.Archived, got.WorktreeRemovalError)
			}
		})
	}
}

// While the daemon cannot list its workspaces it does not know who uses a worktree.
func TestWorktreeStaysWhileTheWorkspacesCannotBeListed(t *testing.T) {
	f := newRemovalFixture(t, "true")
	db, err := sql.Open("sqlite", "file:"+filepath.Join(f.home, "kaji.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Nobody can tell which folder this workspace uses: its record cannot be read, and SQLite lets its text key be NULL.
	if _, err := db.ExecContext(f.ctx, `INSERT INTO workspaces (id, cwd, data, updated_at) VALUES (NULL, '', 'damaged', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cl.ArchiveWorkspaceWithWorktree(f.ctx, f.ws.ID, true); err == nil || !strings.Contains(err.Error(), "could not tell whether another workspace uses") {
		t.Errorf("archive = %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.ws.Cwd, "README.md")); err != nil {
		t.Fatalf("the worktree was deleted: %v", err)
	}
	if _, err := db.ExecContext(f.ctx, `DELETE FROM workspaces WHERE id IS NULL`); err != nil {
		t.Fatal(err)
	}
	f.archive(true)
	f.removed()
}
