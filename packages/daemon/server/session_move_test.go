//go:build !js

package server

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// moveFixture is a source daemon linked to a destination daemon, both with checkouts of one origin, and an idle session with unpushed work on the source.
type moveFixture struct {
	src, dst     *Daemon
	srcCli       *client.Client
	host         protocol.ConnectedHost
	session      protocol.SessionSnapshot
	srcRepo      string
	dstRepo      string
	originRemote string
}

func newMoveFixture(t *testing.T, ctx context.Context, dstHasProject bool) moveFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	var f moveFixture
	f.originRemote = filepath.Join(home, "remotes", "billing-api.git")
	if err := os.MkdirAll(filepath.Dir(f.originRemote), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, home, "init", "--quiet", "--bare", "-b", "main", f.originRemote)
	f.srcRepo = filepath.Join(home, "laptop", "billing-api")
	gitT(t, home, "clone", "--quiet", f.originRemote, f.srcRepo)
	gitT(t, f.srcRepo, "config", "user.email", "test@kaji.dev")
	gitT(t, f.srcRepo, "config", "user.name", "Kaji Test")
	if err := os.WriteFile(filepath.Join(f.srcRepo, "invoice.go"), []byte("package billing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.srcRepo, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, f.srcRepo, "add", ".")
	gitT(t, f.srcRepo, "commit", "--quiet", "-m", "initial")
	gitT(t, f.srcRepo, "push", "--quiet", "origin", "main")
	gitT(t, f.srcRepo, "switch", "--quiet", "-c", "feature/retry-invoices")
	if err := os.WriteFile(filepath.Join(f.srcRepo, "retry.go"), []byte("package billing\n\nfunc Retry() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, f.srcRepo, "add", ".")
	gitT(t, f.srcRepo, "commit", "--quiet", "-m", "retry failed invoices")

	f.src = startTestDaemon(t, t.TempDir())
	f.dst = startTestDaemon(t, t.TempDir())
	f.srcCli = dialTestClient(t, ctx, client.Options{URL: f.src.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	dstCli := dialTestClient(t, ctx, client.Options{URL: f.dst.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if dstHasProject {
		f.dstRepo = filepath.Join(home, "server", "billing-api")
		gitT(t, home, "clone", "--quiet", f.originRemote, f.dstRepo)
		if _, err := dstCli.CreateProject(ctx, protocol.CreateProjectRequest{Path: f.dstRepo}); err != nil {
			t.Fatal(err)
		}
	}

	proj, err := f.srcCli.CreateProject(ctx, protocol.CreateProjectRequest{Path: f.srcRepo})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := f.srcCli.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Cwd: f.srcRepo})
	if err != nil {
		t.Fatal(err)
	}
	f.session, err = f.srcCli.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Cwd: f.srcRepo, Config: protocol.SessionConfig{Provider: "demo", Mode: "full-access", Title: "Retry failed invoices"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.srcCli.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: f.session.ID, Text: "Retry failed invoices nightly"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srcCli.WaitForFinish(ctx, f.session.ID, 15000); err != nil {
		t.Fatal(err)
	}
	// Uncommitted work: a tracked edit, a new file and an ignored secret.
	if err := os.WriteFile(filepath.Join(f.srcRepo, "invoice.go"), []byte("package billing\n\nconst MaxRetries = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.srcRepo, "NOTES.md"), []byte("retry with backoff\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.srcRepo, ".env"), []byte("STRIPE_KEY=secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	f.host, err = f.srcCli.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: f.dst.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "host link online", func() bool {
		_, _, err := f.src.conn.links.Client(f.host.ID)
		return err == nil
	})
	return f
}

func waitMove(t *testing.T, ctx context.Context, cl *client.Client, moveID string) protocol.SessionMoveSnapshot {
	t.Helper()
	var last protocol.SessionMoveSnapshot
	waitFor(t, 60*time.Second, "move "+moveID+" to finish", func() bool {
		list, err := cl.ListSessionMoves(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range list {
			if m.ID == moveID {
				last = m
				return m.Finished()
			}
		}
		return false
	})
	return last
}

func TestSessionMoveContinuesOnConnectedHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newMoveFixture(t, ctx, true)

	est, err := f.srcCli.EstimateSessionMove(ctx, protocol.SessionMoveRequest{SessionID: f.session.ID, HostID: f.host.ID})
	if err != nil {
		t.Fatal(err)
	}
	if est.Blocked(false) || est.Files != 2 || est.Commits != 1 || est.Branch != "feature/retry-invoices" || est.Project != "billing-api" || est.HostName != "Build Server" {
		t.Fatalf("estimate %+v", est)
	}

	start, err := f.srcCli.StartSessionMove(ctx, protocol.SessionMoveRequest{SessionID: f.session.ID, HostID: f.host.ID, Mode: protocol.SessionMoveModeMove})
	if err != nil {
		t.Fatal(err)
	}
	done := waitMove(t, ctx, f.srcCli, start.ID)
	if done.Phase != protocol.SessionMoveDone || done.Result == nil || done.SentBytes != done.TotalBytes || done.TotalBytes == 0 {
		t.Fatalf("move %+v", done)
	}
	res := *done.Result
	if res.ServerID != f.dst.cfgMgr.ServerID() || res.Branch != "feature/retry-invoices" {
		t.Fatalf("result %+v", res)
	}

	// The destination continues in a new worktree with the commits, edits and new files; the ignored secret stayed behind.
	moved, ok := f.dst.sessions.Get(res.SessionID)
	if !ok {
		t.Fatal("moved session missing on the destination")
	}
	if moved.Provider != "demo" || moved.Mode != protocol.SessionModeDefault || moved.Status != protocol.SessionStatusIdle || moved.Title != f.session.Title || moved.Cwd != res.Cwd {
		t.Fatalf("moved session %+v", moved)
	}
	if got, want := moved.Labels[protocol.LabelContinuedFrom], protocol.SessionMoveLink(f.src.cfgMgr.ServerID(), f.session.ID); got != want {
		t.Fatalf("continued-from label %q, want %q", got, want)
	}
	// It is the same task, and the source knows where that goes on.
	if got, want := moved.Labels[protocol.LabelTaskID], protocol.TaskIDOf(f.session); got != want {
		t.Fatalf("task label %q, want %q", got, want)
	}
	waitTask(t, f.src, res.SessionID, "the task to go on", func(r protocol.TaskRecord) bool {
		return r.ID == protocol.TaskIDOf(f.session) && r.ServerID == f.dst.ServerID() && r.HostName == "Build Server" && r.Status == protocol.TaskDone
	})
	for name, want := range map[string]string{
		"invoice.go": "package billing\n\nconst MaxRetries = 3\n",
		"retry.go":   "package billing\n\nfunc Retry() {}\n",
		"NOTES.md":   "retry with backoff\n",
	} {
		if b, err := os.ReadFile(filepath.Join(res.Cwd, name)); err != nil || string(b) != want {
			t.Fatalf("%s = %q, %v", name, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(res.Cwd, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ignored .env moved: %v", err)
	}
	srcRows, err := f.src.sessions.MoveTimeline(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	dstRows, err := f.dst.sessions.MoveTimeline(res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(srcRows) == 0 || len(dstRows) != len(srcRows) {
		t.Fatalf("timeline: source %d rows, destination %d", len(srcRows), len(dstRows))
	}

	// The source is read-only with a link to the new session.
	srcSession, _ := f.src.sessions.Get(f.session.ID)
	serverID, sessionID, hostName, ok := protocol.SessionMovedTo(srcSession)
	if !ok || serverID != res.ServerID || sessionID != res.SessionID || hostName != "Build Server" {
		t.Fatalf("moved-to labels %+v", srcSession.Labels)
	}
	if _, err := f.srcCli.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: f.session.ID, Text: "one more thing"}); err == nil || !strings.Contains(err.Error(), session.ErrSessionMoved.Error()) {
		t.Fatalf("prompt to a moved session: %v", err)
	}
	if again, err := f.srcCli.EstimateSessionMove(ctx, protocol.SessionMoveRequest{SessionID: f.session.ID, HostID: f.host.ID}); err != nil || !again.HasBlocker(protocol.SessionMoveBlockMoved) {
		t.Fatalf("estimate of a moved session %+v, %v", again.Blockers, err)
	}

	// Importing the same copy id again returns the first result without a second session.
	var repeat protocol.SessionImportResult
	if err := f.src.conn.links.Call(ctx, f.host.ID, protocol.MsgSessionImportReq, protocol.SessionImportRequest{CopyID: start.ID}, &repeat); err != nil {
		t.Fatal(err)
	}
	if repeat.SessionID != res.SessionID || repeat.WorkspaceID != res.WorkspaceID {
		t.Fatalf("repeated import %+v, first %+v", repeat, res)
	}
	if err := f.srcCli.CancelSessionMove(ctx, start.ID); err == nil {
		t.Fatal("a finished move was canceled")
	}
}

func TestSessionCopyAddsMissingProject(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newMoveFixture(t, ctx, false)

	est, err := f.srcCli.EstimateSessionMove(ctx, protocol.SessionMoveRequest{SessionID: f.session.ID, HostID: f.host.ID, Mode: protocol.SessionMoveModeCopy})
	if err != nil {
		t.Fatal(err)
	}
	if !est.HasBlocker(protocol.SessionMoveBlockProjectMissing) || !est.Blocked(false) || est.Blocked(true) {
		t.Fatalf("estimate %+v", est.Blockers)
	}
	if _, err := f.srcCli.StartSessionMove(ctx, protocol.SessionMoveRequest{SessionID: f.session.ID, HostID: f.host.ID, Mode: protocol.SessionMoveModeCopy}); err != nil {
		t.Fatal(err)
	}
	failed, err := f.srcCli.ListSessionMoves(ctx)
	if err != nil || len(failed) != 1 {
		t.Fatalf("moves %+v, %v", failed, err)
	}
	if got := waitMove(t, ctx, f.srcCli, failed[0].ID); got.Phase != protocol.SessionMoveFailed || !strings.Contains(got.Error, "no project") {
		t.Fatalf("copy without the project: %+v", got)
	}

	start, err := f.srcCli.StartSessionMove(ctx, protocol.SessionMoveRequest{SessionID: f.session.ID, HostID: f.host.ID, Mode: protocol.SessionMoveModeCopy, AddProject: true})
	if err != nil {
		t.Fatal(err)
	}
	done := waitMove(t, ctx, f.srcCli, start.ID)
	if done.Phase != protocol.SessionMoveDone || done.Result == nil {
		t.Fatalf("copy %+v", done)
	}
	// The clone mirrors the source checkout's path under the home, next to the source since both hosts share one home here.
	proj, ok, err := f.dst.store.GetProject(done.Result.ProjectID)
	if err != nil || !ok || proj.Path != f.srcRepo+" 2" {
		t.Fatalf("cloned project %+v %v %v", proj, ok, err)
	}
	if copied, _ := f.dst.sessions.Get(done.Result.SessionID); copied.Labels[protocol.LabelTaskID] != "" {
		t.Fatalf("a copy is the same task as its source: %+v", copied.Labels)
	}
	// A copy leaves the source as it was.
	srcSession, _ := f.src.sessions.Get(f.session.ID)
	if _, _, _, moved := protocol.SessionMovedTo(srcSession); moved {
		t.Fatalf("a copy marked the source moved: %+v", srcSession.Labels)
	}
	if _, err := f.srcCli.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: f.session.ID, Text: "keep going here"}); err != nil {
		t.Fatal(err)
	}
}

// The link to the destination may drop while it imports, which can take minutes. The destination goes on, so the source has to ask again instead of reporting a failure and leaving the session on both hosts.
func TestSessionMoveSurvivesALostLink(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newMoveFixture(t, ctx, true)
	f.dst.moves.importMu.Lock()
	start, err := f.srcCli.StartSessionMove(ctx, protocol.SessionMoveRequest{SessionID: f.session.ID, HostID: f.host.ID, Mode: protocol.SessionMoveModeMove})
	if err != nil {
		f.dst.moves.importMu.Unlock()
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the import to reach the destination", func() bool {
		f.src.moves.mu.Lock()
		defer f.src.moves.mu.Unlock()
		j := f.src.moves.jobs[start.ID]
		return j != nil && j.snap.Phase == protocol.SessionMoveImporting
	})
	for _, c := range f.dst.clientsSnapshot() {
		_ = c.transport.Close(websocket.StatusGoingAway, "link dropped")
	}
	f.dst.moves.importMu.Unlock()
	done := waitMove(t, ctx, f.srcCli, start.ID)
	if done.Phase != protocol.SessionMoveDone || done.Result == nil {
		t.Fatalf("move %+v", done)
	}
	if _, ok := f.dst.sessions.Get(done.Result.SessionID); !ok {
		t.Fatal("moved session missing on the destination")
	}
}

func TestSessionMoveUploadChecksIntegrity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	body := []byte(`[{"type":"user_message","text":"hi"}]`)
	bad := protocol.SessionMovePart{Name: protocol.SessionMovePartTimeline, Size: int64(len(body)), SHA256: strings.Repeat("0", 64)}
	if err := cl.UploadMovePart(ctx, "mv-integrity", bad, bytes.NewReader(body), nil); err == nil || !strings.Contains(err.Error(), "integrity") {
		t.Fatalf("corrupt part: %v", err)
	}
	if _, err := os.Stat(filepath.Join(d.moveStagingDir("mv-integrity"), protocol.SessionMovePartTimeline)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a corrupt part was kept: %v", err)
	}
	unknown := protocol.SessionMovePart{Name: "../escape", Size: 1, SHA256: strings.Repeat("0", 64)}
	if err := cl.UploadMovePart(ctx, "mv-integrity", unknown, bytes.NewReader([]byte("x")), nil); err == nil || !strings.Contains(err.Error(), "unknown move part") {
		t.Fatalf("unknown part: %v", err)
	}
	if _, err := d.importSession(ctx, protocol.SessionImportRequest{CopyID: "mv-integrity", Parts: []protocol.SessionMovePart{bad}}); err == nil {
		t.Fatal("import of a package with a missing part succeeded")
	}
}

func TestSessionMoveProposalIsWithdrawnByAMessage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sessions.ProposeMove(ag.ID, protocol.SessionMoveProposal{HostID: "h1", HostName: "Build Server", Mode: protocol.SessionMoveModeMove}); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.sessions.Get(ag.ID); got.MoveProposal == nil || got.MoveProposal.HostName != "Build Server" {
		t.Fatalf("proposal %+v", got.MoveProposal)
	}
	if err := cl.DismissSessionMoveProposal(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.sessions.Get(ag.ID); got.MoveProposal != nil {
		t.Fatal("dismissed proposal kept")
	}
	if _, err := d.sessions.ProposeMove(ag.ID, protocol.SessionMoveProposal{HostID: "h1", Mode: protocol.SessionMoveModeCopy}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "actually stay here"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.sessions.Get(ag.ID); got.MoveProposal != nil {
		t.Fatal("a message did not withdraw the proposal")
	}
}
