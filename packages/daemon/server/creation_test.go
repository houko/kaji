//go:build !js

package server_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func connectTestClient(t *testing.T, ctx context.Context, d *server.Daemon, handlers client.EventHandlers) *client.Client {
	t.Helper()
	cl := client.New(client.Options{URL: d.WSURL()}, handlers)
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { cl.Close() })
	return cl
}

func countUserRows(t *testing.T, ctx context.Context, cl *client.Client, sessionID string) int {
	t.Helper()
	tl, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, row := range tl.Rows {
		if row.Item.Type == protocol.TimelineUserMessage {
			n++
		}
	}
	return n
}

func TestKeyedWorkspaceCreationIsIdempotentAcrossRestart(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var mu sync.Mutex
	var phases []protocol.CreationPhase
	cl := connectTestClient(t, ctx, d, client.EventHandlers{
		OnCreationUpdate: func(s protocol.CreationSnapshot) {
			mu.Lock()
			phases = append(phases, s.Phase)
			mu.Unlock()
		},
	})
	req := protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Keyed demo",
		InitialSession: &protocol.SessionConfig{Provider: "demo"},
		InitialPrompt:  "Summarize the demo files",
		IdempotencyKey: "ws-key-1",
		Subscribe:      true,
	}
	nameless := protocol.CreateWorkspaceRequest{Cwd: dir, InitialSession: &protocol.SessionConfig{Title: "No provider"}, InitialPrompt: "hi"}
	if _, err := cl.CreateWorkspace(ctx, nameless); err == nil || !strings.Contains(err.Error(), "no provider given") {
		t.Fatalf("a workspace whose session names no provider: %v", err)
	}
	first, err := cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if first.Session == nil || first.Creation == nil || first.Creation.Phase != protocol.CreationCompleted {
		t.Fatalf("unexpected first response: %+v", first)
	}
	mu.Lock()
	got := append([]protocol.CreationPhase(nil), phases...)
	mu.Unlock()
	want := []protocol.CreationPhase{protocol.CreationAccepted, protocol.CreationWorkspaceReady, protocol.CreationSessionReady, protocol.CreationPromptStarted, protocol.CreationCompleted}
	if strings.Join(phaseStrings(got), ",") != strings.Join(phaseStrings(want), ",") {
		t.Fatalf("progress phases = %v, want %v", got, want)
	}

	// The retry a client sends after a dropped socket replays the result.
	again, err := cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if again.Workspace.ID != first.Workspace.ID || again.Session == nil || again.Session.ID != first.Session.ID {
		t.Fatalf("retry created new resources: %s/%v vs %s/%s", again.Workspace.ID, again.Session, first.Workspace.ID, first.Session.ID)
	}

	conflict := req
	conflict.Title = "Other title"
	if _, err := cl.CreateWorkspace(ctx, conflict); err == nil || !strings.Contains(err.Error(), "workspace_request_key_conflict") {
		t.Fatalf("expected key conflict, got %v", err)
	}

	sub, err := cl.SubscribeCreation(ctx, protocol.CreationKindWorkspace, "ws-key-1", false)
	if err != nil {
		t.Fatal(err)
	}
	if sub == nil || sub.Phase != protocol.CreationCompleted || sub.WorkspaceID != first.Workspace.ID {
		t.Fatalf("subscribe snapshot = %+v", sub)
	}
	if missing, err := cl.SubscribeCreation(ctx, protocol.CreationKindWorkspace, "never-sent", true); err != nil || missing != nil {
		t.Fatalf("unknown key should yield nil snapshot, got %+v / %v", missing, err)
	}
	if _, err := cl.WaitForFinish(ctx, first.Session.ID, 10000); err != nil {
		t.Fatal(err)
	}
	cl.Close()
	d.Close()

	// Receipts survive a daemon restart.
	d2, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	cl2 := connectTestClient(t, ctx, d2, client.EventHandlers{})
	afterRestart, err := cl2.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if afterRestart.Workspace.ID != first.Workspace.ID {
		t.Fatalf("restart replay created a new workspace %s", afterRestart.Workspace.ID)
	}
	list, err := cl2.ListWorkspaces(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("expected one workspace, got %d", len(list))
	}
	sessions, err := cl2.ListSessions(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected one session, got %d", len(sessions))
	}
	if n := countUserRows(t, ctx, cl2, first.Session.ID); n != 1 {
		t.Fatalf("initial prompt delivered %d times", n)
	}
}

func TestKeyedSessionCreationAndClientMessageID(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := connectTestClient(t, ctx, d, client.EventHandlers{})

	req := protocol.CreateSessionRequest{
		Cwd:            t.TempDir(),
		Config:         protocol.SessionConfig{Provider: "demo"},
		Prompt:         "Summarize the repository layout",
		IdempotencyKey: "session-key-1",
	}
	first, err := cl.CreateSession(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if first.Title != "Summarize the repository layout" {
		t.Fatalf("title should derive from the prompt, got %q", first.Title)
	}
	second, err := cl.CreateSession(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("retry created a second session: %s vs %s", second.ID, first.ID)
	}
	if _, err := cl.WaitForFinish(ctx, first.ID, 10000); err != nil {
		t.Fatal(err)
	}

	msg := protocol.SendSessionMessageRequest{SessionID: first.ID, Text: "Now list the tests", ClientMessageID: "cm-42"}
	if _, err := cl.SendMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, msg); err != nil {
		t.Fatalf("retried send: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, first.ID, 10000); err != nil {
		t.Fatal(err)
	}
	if n := countUserRows(t, ctx, cl, first.ID); n != 2 {
		t.Fatalf("expected the prompt plus one follow-up, got %d user rows", n)
	}
	msg.Text = "Different text"
	if _, err := cl.SendMessage(ctx, msg); err == nil || !strings.Contains(err.Error(), "session_request_key_conflict") {
		t.Fatalf("expected key conflict, got %v", err)
	}
	sessions, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected one session, got %d", len(sessions))
	}
}

func phaseStrings(ps []protocol.CreationPhase) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	return out
}

func TestClientReportsConnectionLostForResend(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := connectTestClient(t, ctx, d, client.EventHandlers{})
	// A permission prompt keeps the turn running, so the wait is still pending when the daemon goes away.
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Run shell verification with permission"})
	if err != nil {
		t.Fatal(err)
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := cl.WaitForFinish(ctx, ag.ID, 15000)
		errCh <- err
	}()
	time.Sleep(200 * time.Millisecond)
	d.Close()
	select {
	case err := <-errCh:
		if !errors.Is(err, client.ErrConnectionLost) {
			t.Fatalf("expected ErrConnectionLost, got %v", err)
		}
	case <-ctx.Done():
		t.Fatal("pending call never failed after the daemon closed")
	}
}

// git may take half an hour for a worktree, so a daemon that stops meanwhile ends it and cleans up, and the next one runs the request the client sends again.
func TestWorkspaceCreationSurvivesADaemonRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	repo := filepath.Join(t.TempDir(), "shop")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "init", "-b", "main")
	gitIn(t, repo, "-c", "user.name=Test", "-c", "user.email=test@kaji.dev", "commit", "--allow-empty", "-m", "init")
	hooks := t.TempDir()
	started := filepath.Join(hooks, "started")
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\ntouch '"+started+"'\nsleep 50\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "config", "core.hooksPath", hooks)
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cl := connectTestClient(t, ctx, d, client.EventHandlers{})
	req := protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Demo", CreateWorktree: true, BranchName: "feat/demo", IdempotencyKey: "ws-restart"}
	failed := make(chan error, 1)
	go func() {
		_, err := cl.CreateWorkspace(ctx, req)
		failed <- err
	}()
	waitFor(t, "the hook to start", func() bool { _, err := os.Stat(started); return err == nil })
	d.Close()
	if err := <-failed; !errors.Is(err, client.ErrConnectionLost) {
		t.Fatalf("error = %v, want the lost connection that makes the client send the request again", err)
	}
	if entries, err := os.ReadDir(filepath.Dir(repo)); err != nil || len(entries) != 1 {
		t.Fatalf("the creation the daemon stopped left %v (%v)", entries, err)
	}

	if err := os.Remove(filepath.Join(hooks, "post-checkout")); err != nil {
		t.Fatal(err)
	}
	next, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(next.Close)
	resp, err := connectTestClient(t, ctx, next, client.EventHandlers{}).CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatalf("the request sent again failed: %v", err)
	}
	if resp.Workspace.Branch != "feat/demo" || resp.Workspace.Kind != protocol.WorkspaceKindWorktree {
		t.Fatalf("workspace = %+v", resp.Workspace)
	}
}

// A creation whose worktree git could not make leaves nothing behind, so the retry with the same key does the work instead of repeating the failure.
func TestWorkspaceCreationRetriesAfterTheWorktreeFailed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	repo := t.TempDir()
	gitIn(t, repo, "init", "-b", "main")
	gitIn(t, repo, "-c", "user.name=Test", "-c", "user.email=test@kaji.dev", "commit", "--allow-empty", "-m", "init")
	hook := filepath.Join(t.TempDir(), "post-checkout")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho no lfs here >&2\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "config", "core.hooksPath", filepath.Dir(hook))
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cl := connectTestClient(t, ctx, d, client.EventHandlers{})
	req := protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Demo", CreateWorktree: true, BranchName: "feat/demo", IdempotencyKey: "ws-hook"}
	if _, err := cl.CreateWorkspace(ctx, req); err == nil || !strings.Contains(err.Error(), "post-checkout hook failed: no lfs here") {
		t.Fatalf("error = %v, want what the hook said", err)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	resp, err := cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatalf("the retry failed: %v", err)
	}
	if resp.Workspace.Branch != "feat/demo" || resp.Workspace.Kind != protocol.WorkspaceKindWorktree {
		t.Fatalf("workspace = %+v", resp.Workspace)
	}
}

func TestWorktreeNeedsARepository(t *testing.T) {
	cl, repo := arenaDaemon(t)
	plain := t.TempDir()
	for _, req := range []protocol.WorktreeCreateRequest{
		{Branch: "q1"},
		{Action: protocol.WorktreeActionBranchOff, Branch: "q1"},
		{Action: protocol.WorktreeActionCheckout, RefName: "q1"},
	} {
		for dir, want := range map[string]string{plain: "is not a Git repository, which a worktree needs", filepath.Join(plain, "nosuch"): "does not exist"} {
			req.RepoRoot = dir
			if res, err := cl.CreateWorktreeWithOptions(t.Context(), req); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "may be left") {
				t.Errorf("creating %+v = %+v, %v, want %q", req, res, err, want)
			}
		}
	}
	bare := filepath.Join(t.TempDir(), "app.git")
	lifecycleGit(t, repo, "clone", "-q", "--bare", repo, bare)
	if res, err := cl.CreateWorktreeWithOptions(t.Context(), protocol.WorktreeCreateRequest{RepoRoot: bare, Branch: "q1"}); err != nil || res.Branch != "q1" {
		t.Errorf("worktree of a bare repository = %+v, %v", res, err)
	}
}

// git would look for a relative directory below the one the daemon was started in.
func TestGitRequestsRefuseARelativeDirectory(t *testing.T) {
	cl, repo := arenaDaemon(t)
	t.Chdir(filepath.Dir(repo))
	name := filepath.Base(repo)
	ctx := t.Context()
	_, status := cl.CheckoutStatus(ctx, name, "")
	_, list := cl.ListWorktrees(ctx, name)
	_, create := cl.CreateWorktreeWithOptions(ctx, protocol.WorktreeCreateRequest{RepoRoot: name, Branch: "stray"})
	_, archive := cl.ArchiveWorktree(ctx, protocol.WorktreeArchiveRequest{RepoRoot: name, Name: "x"})
	for what, err := range map[string]error{"status": status, "list": list, "create": create, "archive": archive} {
		if err == nil || !strings.Contains(err.Error(), "is not an absolute path") {
			t.Errorf("%s of a relative directory: %v", what, err)
		}
	}
	if st, err := cl.CheckoutStatus(ctx, repo, ""); err != nil || !st.IsGitRepo {
		t.Errorf("status of %s = %+v, %v", repo, st, err)
	}
}

func TestWorkspaceNeedsItsDirectoryAndForAWorktreeARepository(t *testing.T) {
	cl, repo := arenaDaemon(t)
	ctx := t.Context()
	plain := t.TempDir()
	missing := filepath.Join(plain, "nosuch")
	refused := func(want string, req protocol.CreateWorkspaceRequest) {
		t.Helper()
		if resp, err := cl.CreateWorkspace(ctx, req); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("creating %+v = %+v, %v, want %q", req, resp.Workspace, err, want)
		}
	}
	refused("not a Git repository", protocol.CreateWorkspaceRequest{Cwd: plain, CreateWorktree: true, BranchName: "feat/zz"})
	refused("not a Git repository", protocol.CreateWorkspaceRequest{Cwd: plain, CreateWorktree: true, WorktreeAction: protocol.WorktreeActionCheckout, RefName: "nosuch"})
	refused("does not exist", protocol.CreateWorkspaceRequest{Cwd: missing})
	refused("does not exist", protocol.CreateWorkspaceRequest{Cwd: missing, CreateWorktree: true, BranchName: "feat/zz"})
	if projects, err := cl.ListProjects(ctx); err != nil || len(projects) != 0 {
		t.Fatalf("refused workspaces left the projects %+v, %v", projects, err)
	}
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: plain})
	if err != nil {
		t.Fatal(err)
	}
	refused("not a Git repository", protocol.CreateWorkspaceRequest{ProjectID: proj.ID, CreateWorktree: true})
	refused("does not exist", protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Cwd: missing})
	file := filepath.Join(plain, "notes.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	refused("is not a directory", protocol.CreateWorkspaceRequest{Cwd: file})
	if list, err := cl.ListWorkspaces(ctx, true); err != nil || len(list) != 0 {
		t.Fatalf("refused workspaces left %+v, %v", list, err)
	}

	// The checkout that asks may be a worktree which is gone by now; the new one is made from the project's.
	if proj, err = cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Cwd: missing, CreateWorktree: true, BranchName: "feat/zz"})
	if err != nil || resp.Workspace.Kind != protocol.WorkspaceKindWorktree {
		t.Fatalf("worktree of the project = %+v, %v", resp.Workspace, err)
	}
	if err := os.RemoveAll(resp.Workspace.Cwd); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: resp.Workspace.ID, Cwd: resp.Workspace.Cwd, Config: protocol.SessionConfig{Provider: "demo"}}); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("a session in a removed directory: %v", err)
	}
}
