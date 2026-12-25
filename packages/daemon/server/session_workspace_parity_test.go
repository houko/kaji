//go:build !js && !windows

package server

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// envProvider reports the environment of every turn.
type envProvider struct {
	*providers.MockProvider
	envs chan map[string]string
}

func (p envProvider) RunTurn(_ context.Context, req providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	p.envs <- maps.Clone(req.Env)
	return providers.TurnResult{}, nil
}

// parityFixture is a worktree workspace with a session, whose repository has two scripts and ignores .env.
type parityFixture struct {
	t    *testing.T
	ctx  context.Context
	d    *Daemon
	cl   *client.Client
	ops  daemonOps
	ws   protocol.Workspace
	ag   protocol.SessionSnapshot
	envs chan map[string]string
}

func newParityFixture(t *testing.T) *parityFixture {
	t.Helper()
	repo := seedCheckoutRepo(t)
	writeFile(t, repo, ".gitignore", ".env\nenv.txt*\n")
	writeFile(t, repo, "kaji.yaml", "scripts:\n  - id: web\n    command: sleep 60\n  - id: env\n    command: env | grep -E '^(KAJI|PASEO|SHOP)_' | sort > env.txt.part; mv env.txt.part env.txt\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-m", "scripts")
	envs := make(chan map[string]string, 8)
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{envProvider{providers.NewMockProvider(), envs}}})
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
	created, err := d.createWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, BranchName: "feat/cart"})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := d.sessions.Create(protocol.CreateSessionRequest{WorkspaceID: created.Workspace.ID, Cwd: created.Workspace.Cwd, Config: protocol.SessionConfig{Provider: "demo", Title: "Cart"}})
	if err != nil {
		t.Fatal(err)
	}
	return &parityFixture{t: t, ctx: ctx, d: d, cl: cl, ops: daemonOps{d: d}, ws: created.Workspace, ag: ag, envs: envs}
}

// occupy starts a terminal and a script in the workspace.
func (f *parityFixture) occupy() {
	f.t.Helper()
	if _, err := f.ops.CreateTerminal(protocol.CreateTerminalRequest{WorkspaceID: f.ws.ID}); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.ops.StartScript(f.ws.ID, f.ws.Cwd, "web"); err != nil {
		f.t.Fatal(err)
	}
	f.check("after the start", false)
}

// check compares the workspace, its session, its terminal and its script with what an archive leaves, or with what a refused one must not touch.
func (f *parityFixture) check(when string, archived bool) {
	f.t.Helper()
	ws, _, err := f.d.store.GetWorkspace(f.ws.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	ag, _ := f.d.sessions.Get(f.ag.ID)
	want := 1
	if archived {
		want = 0
		// A script told to stop ends a moment later.
		waitFor(f.t, 10*time.Second, "the scripts to end", func() bool {
			running, err := f.cl.RunningScripts(f.ctx)
			return err == nil && len(running) == 0
		})
	}
	running, err := f.cl.RunningScripts(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	if terminals := f.d.terminals.List(f.ws.ID); ws.Archived != archived || ag.Archived != archived || len(terminals) != want || len(running) != want {
		f.t.Fatalf("%s: workspace archived %v, session archived %v, %d terminals, %d scripts; want archived %v", when, ws.Archived, ag.Archived, len(terminals), len(running), archived)
	}
}

func (f *parityFixture) refused(what string, names ...string) {
	f.t.Helper()
	_, err := f.ops.ArchiveWorkspace(f.ctx, f.ws.ID, true)
	if err == nil {
		f.t.Fatalf("archived with %s", what)
	}
	for _, name := range append(names, "ask the user") {
		if !strings.Contains(err.Error(), name) {
			f.t.Fatalf("refusal with %s does not say %q: %v", what, name, err)
		}
	}
	f.check("refused with "+what, false)
	if !isDir(f.ws.Cwd) {
		f.t.Fatalf("the worktree with %s was deleted", what)
	}
}

func TestSessionArchivesAWorkspaceLikeTheUser(t *testing.T) {
	f := newParityFixture(t)
	f.occupy()

	writeFile(t, f.ws.Cwd, ".env", "SHOP_KEY=1\n")
	f.refused("a .env", ".env")
	if err := os.Remove(filepath.Join(f.ws.Cwd, ".env")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.ws.Cwd, "app.txt", "changed\n")
	f.refused("a change", "uncommitted")
	gitCmd(t, f.ws.Cwd, "checkout", "--", "app.txt")
	writeFile(t, f.ws.Cwd, "draft.txt", "new\n")
	f.refused("a new file", "uncommitted")
	if err := os.Remove(filepath.Join(f.ws.Cwd, "draft.txt")); err != nil {
		t.Fatal(err)
	}

	gitCmd(t, f.ws.Cwd, "checkout", "--detach")
	gitCmd(t, f.ws.Cwd, "commit", "--allow-empty", "-m", "try")
	f.refused("a commit on no branch", "no branch")
	gitCmd(t, f.ws.Cwd, "checkout", "feat/cart")

	if ws, err := f.ops.ArchiveWorkspace(f.ctx, f.ws.ID, true); err != nil || !ws.Archived {
		t.Fatalf("archive: %+v, %v", ws, err)
	}
	f.check("archived", true)
	f.d.waitWorktreeRemoval(f.ws.ID)
	if isDir(f.ws.Cwd) {
		t.Fatal("the clean worktree stayed")
	}
	if _, err := f.d.undoArchiveWorkspace(f.ctx, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	if ag, _ := f.d.sessions.Get(f.ag.ID); ag.Archived || !isDir(f.ws.Cwd) {
		t.Fatalf("undo: session archived %v, worktree there %v", ag.Archived, isDir(f.ws.Cwd))
	}
}

func TestSessionArchiveKeepsASharedWorktree(t *testing.T) {
	f := newParityFixture(t)
	other, err := f.d.createWorkspace(f.ctx, protocol.CreateWorkspaceRequest{Cwd: f.ws.Cwd, Title: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.ws.Cwd, ".env", "SHOP_KEY=1\n")
	writeFile(t, f.ws.Cwd, "app.txt", "changed\n")
	if _, err := f.ops.ArchiveWorkspace(f.ctx, f.ws.ID, true); err != nil {
		t.Fatal(err)
	}
	f.d.waitWorktreeRemoval(f.ws.ID)
	if !isDir(other.Workspace.Cwd) {
		t.Fatal("the worktree went while another workspace uses it")
	}
}

func TestScheduleArchiveStopsItsWorkspace(t *testing.T) {
	f := newParityFixture(t)
	f.occupy()
	if err := (scheduleWorkspaceOps{d: f.d}).ArchiveWorkspace(f.ctx, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	f.check("archived by a schedule", true)
	if !isDir(f.ws.Cwd) {
		t.Fatal("the worktree of a schedule run was deleted")
	}
}

func TestSessionStartsScriptsWithTheUsersEnvironment(t *testing.T) {
	f := newParityFixture(t)
	writeFile(t, f.ws.Cwd, ".env", "SHOP_KEY=1\n")
	out := filepath.Join(f.ws.Cwd, "env.txt")
	printed := func(start func() (protocol.ScriptStatus, error)) string {
		t.Helper()
		_ = os.Remove(out)
		if _, err := start(); err != nil {
			t.Fatal(err)
		}
		var got []byte
		waitFor(t, 10*time.Second, "the script's environment", func() bool {
			var err error
			got, err = os.ReadFile(out)
			return err == nil
		})
		waitFor(t, 10*time.Second, "the script to end", func() bool {
			running, err := f.cl.RunningScripts(f.ctx)
			return err == nil && len(running) == 0
		})
		return string(got)
	}
	user := printed(func() (protocol.ScriptStatus, error) { return f.cl.StartScript(f.ctx, f.ws.ID, f.ws.Cwd, "env") })
	session := printed(func() (protocol.ScriptStatus, error) { return f.ops.StartScript(f.ws.ID, f.ws.Cwd, "env") })
	port := "KAJI_WORKTREE_PORT=" + strconv.Itoa(f.ws.WorktreePort) + "\n"
	if !strings.Contains(user, port) || !strings.Contains(user, "SHOP_KEY=1\n") || session != user {
		t.Fatalf("environment of the user's script:\n%s\nand of the session's:\n%s", user, session)
	}

	term, err := f.ops.CreateTerminal(protocol.CreateTerminalRequest{WorkspaceID: f.ws.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ops.WriteTerminal(term.ID, []byte("echo \"port:$KAJI_WORKTREE_PORT:\"\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "the port in the session's terminal", func() bool {
		text, err := f.ops.CaptureTerminal(term.ID)
		return err == nil && strings.Contains(text, "port:"+strconv.Itoa(f.ws.WorktreePort)+":")
	})
}

// Only the user can trust a workspace that came from a fork.
func TestSessionCannotStartScriptsOfAnUntrustedWorkspace(t *testing.T) {
	f := newParityFixture(t)
	if _, _, err := f.d.store.UpdateWorkspace(f.ws.ID, func(ws *protocol.Workspace) bool {
		ws.UntrustedSource = &protocol.UntrustedWorkspaceSource{Forge: "github", Number: 9, HeadRepository: "contrib/shop"}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ops.StartScript(f.ws.ID, f.ws.Cwd, "web"); err == nil || !strings.Contains(err.Error(), "blocked for PR #9") {
		t.Fatalf("script of an untrusted workspace: %v", err)
	}
	if running, err := f.cl.RunningScripts(f.ctx); err != nil || len(running) != 0 {
		t.Fatalf("running scripts = %+v, %v", running, err)
	}
}

// A turn knows the worktree's port, but not the .env: an API key in it would move the session's CLI from a subscription to paid use. Its environment also stays the same when the branch is renamed, as a provider that keeps a process per session replaces it when the environment changes, and ends its background work with it.
func TestTurnEnvironmentOfAWorktree(t *testing.T) {
	f := newParityFixture(t)
	writeFile(t, f.ws.Cwd, ".env", "ANTHROPIC_API_KEY=key\n")
	turn := func() map[string]string {
		t.Helper()
		if _, err := f.d.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: f.ag.ID, Text: "Start the server"}); err != nil {
			t.Fatal(err)
		}
		env := <-f.envs
		if _, err := f.d.sessions.WaitForFinish(f.ctx, f.ag.ID); err != nil {
			t.Fatal(err)
		}
		return env
	}
	env := turn()
	if env["KAJI_WORKTREE_PORT"] != strconv.Itoa(f.ws.WorktreePort) || env["KAJI_WORKTREE_PATH"] != f.ws.Cwd || env["KAJI_WORKSPACE_ID"] != f.ws.ID {
		t.Fatalf("turn environment = %v", env)
	}
	if _, ok := env["ANTHROPIC_API_KEY"]; ok {
		t.Fatal("the turn got the workspace's .env")
	}
	if _, _, err := f.d.store.UpdateWorkspace(f.ws.ID, func(ws *protocol.Workspace) bool { ws.Branch = "feat/checkout"; return true }); err != nil {
		t.Fatal(err)
	}
	if again := turn(); !maps.Equal(again, env) {
		t.Fatalf("turn environment after the branch was renamed = %v, want %v", again, env)
	}
}
