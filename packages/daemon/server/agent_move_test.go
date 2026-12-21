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

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agent"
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

// moveFixture is a source daemon linked to a destination daemon, both with checkouts of one origin, and an idle agent with unpushed work on the source.
type moveFixture struct {
	src, dst     *Daemon
	srcCli       *client.Client
	host         protocol.ConnectedHost
	agent        protocol.AgentSnapshot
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
	f.agent, err = f.srcCli.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: ws.Workspace.ID, Cwd: f.srcRepo, Config: protocol.AgentConfig{Provider: "demo", Mode: "full-access", Title: "Retry failed invoices"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.srcCli.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: f.agent.ID, Text: "Retry failed invoices nightly"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srcCli.WaitForFinish(ctx, f.agent.ID, 15000); err != nil {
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

func waitMove(t *testing.T, ctx context.Context, cl *client.Client, moveID string) protocol.AgentMoveSnapshot {
	t.Helper()
	var last protocol.AgentMoveSnapshot
	waitFor(t, 60*time.Second, "move "+moveID+" to finish", func() bool {
		list, err := cl.ListAgentMoves(ctx)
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

func TestAgentMoveContinuesOnConnectedHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newMoveFixture(t, ctx, true)

	est, err := f.srcCli.EstimateAgentMove(ctx, protocol.AgentMoveRequest{AgentID: f.agent.ID, HostID: f.host.ID})
	if err != nil {
		t.Fatal(err)
	}
	if est.Blocked(false) || est.Files != 2 || est.Commits != 1 || est.Branch != "feature/retry-invoices" || est.Project != "billing-api" || est.HostName != "Build Server" {
		t.Fatalf("estimate %+v", est)
	}

	start, err := f.srcCli.StartAgentMove(ctx, protocol.AgentMoveRequest{AgentID: f.agent.ID, HostID: f.host.ID, Mode: protocol.AgentMoveModeMove})
	if err != nil {
		t.Fatal(err)
	}
	done := waitMove(t, ctx, f.srcCli, start.ID)
	if done.Phase != protocol.AgentMoveDone || done.Result == nil || done.SentBytes != done.TotalBytes || done.TotalBytes == 0 {
		t.Fatalf("move %+v", done)
	}
	res := *done.Result
	if res.ServerID != f.dst.cfgMgr.ServerID() || res.Branch != "feature/retry-invoices" {
		t.Fatalf("result %+v", res)
	}

	// The destination continues in a new worktree with the commits, edits and new files; the ignored secret stayed behind.
	moved, ok := f.dst.agents.Get(res.AgentID)
	if !ok {
		t.Fatal("moved agent missing on the destination")
	}
	if moved.Provider != "demo" || moved.Mode != protocol.AgentModeDefault || moved.Status != protocol.AgentStatusIdle || moved.Title != f.agent.Title || moved.Cwd != res.Cwd {
		t.Fatalf("moved agent %+v", moved)
	}
	if got, want := moved.Labels[protocol.LabelContinuedFrom], protocol.AgentMoveLink(f.src.cfgMgr.ServerID(), f.agent.ID); got != want {
		t.Fatalf("continued-from label %q, want %q", got, want)
	}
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
	srcRows, err := f.src.agents.MoveTimeline(f.agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	dstRows, err := f.dst.agents.MoveTimeline(res.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if len(srcRows) == 0 || len(dstRows) != len(srcRows) {
		t.Fatalf("timeline: source %d rows, destination %d", len(srcRows), len(dstRows))
	}

	// The source is read-only with a link to the new agent.
	srcAgent, _ := f.src.agents.Get(f.agent.ID)
	serverID, agentID, hostName, ok := protocol.AgentMovedTo(srcAgent)
	if !ok || serverID != res.ServerID || agentID != res.AgentID || hostName != "Build Server" {
		t.Fatalf("moved-to labels %+v", srcAgent.Labels)
	}
	if _, err := f.srcCli.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: f.agent.ID, Text: "one more thing"}); err == nil || !strings.Contains(err.Error(), agent.ErrAgentMoved.Error()) {
		t.Fatalf("prompt to a moved agent: %v", err)
	}
	if again, err := f.srcCli.EstimateAgentMove(ctx, protocol.AgentMoveRequest{AgentID: f.agent.ID, HostID: f.host.ID}); err != nil || !again.HasBlocker(protocol.AgentMoveBlockMoved) {
		t.Fatalf("estimate of a moved agent %+v, %v", again.Blockers, err)
	}

	// Importing the same copy id again returns the first result without a second agent.
	var repeat protocol.AgentImportResult
	if err := f.src.conn.links.Call(ctx, f.host.ID, protocol.MsgAgentImportReq, protocol.AgentImportRequest{CopyID: start.ID}, &repeat); err != nil {
		t.Fatal(err)
	}
	if repeat.AgentID != res.AgentID || repeat.WorkspaceID != res.WorkspaceID {
		t.Fatalf("repeated import %+v, first %+v", repeat, res)
	}
	if err := f.srcCli.CancelAgentMove(ctx, start.ID); err == nil {
		t.Fatal("a finished move was canceled")
	}
}

func TestAgentCopyAddsMissingProject(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newMoveFixture(t, ctx, false)

	est, err := f.srcCli.EstimateAgentMove(ctx, protocol.AgentMoveRequest{AgentID: f.agent.ID, HostID: f.host.ID, Mode: protocol.AgentMoveModeCopy})
	if err != nil {
		t.Fatal(err)
	}
	if !est.HasBlocker(protocol.AgentMoveBlockProjectMissing) || !est.Blocked(false) || est.Blocked(true) {
		t.Fatalf("estimate %+v", est.Blockers)
	}
	if _, err := f.srcCli.StartAgentMove(ctx, protocol.AgentMoveRequest{AgentID: f.agent.ID, HostID: f.host.ID, Mode: protocol.AgentMoveModeCopy}); err != nil {
		t.Fatal(err)
	}
	failed, err := f.srcCli.ListAgentMoves(ctx)
	if err != nil || len(failed) != 1 {
		t.Fatalf("moves %+v, %v", failed, err)
	}
	if got := waitMove(t, ctx, f.srcCli, failed[0].ID); got.Phase != protocol.AgentMoveFailed || !strings.Contains(got.Error, "no project") {
		t.Fatalf("copy without the project: %+v", got)
	}

	start, err := f.srcCli.StartAgentMove(ctx, protocol.AgentMoveRequest{AgentID: f.agent.ID, HostID: f.host.ID, Mode: protocol.AgentMoveModeCopy, AddProject: true})
	if err != nil {
		t.Fatal(err)
	}
	done := waitMove(t, ctx, f.srcCli, start.ID)
	if done.Phase != protocol.AgentMoveDone || done.Result == nil {
		t.Fatalf("copy %+v", done)
	}
	// The clone mirrors the source checkout's path under the home, next to the source since both hosts share one home here.
	proj, ok, err := f.dst.store.GetProject(done.Result.ProjectID)
	if err != nil || !ok || proj.Path != f.srcRepo+" 2" {
		t.Fatalf("cloned project %+v %v %v", proj, ok, err)
	}
	// A copy leaves the source as it was.
	srcAgent, _ := f.src.agents.Get(f.agent.ID)
	if _, _, _, moved := protocol.AgentMovedTo(srcAgent); moved {
		t.Fatalf("a copy marked the source moved: %+v", srcAgent.Labels)
	}
	if _, err := f.srcCli.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: f.agent.ID, Text: "keep going here"}); err != nil {
		t.Fatal(err)
	}
}

func TestAgentMoveUploadChecksIntegrity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	body := []byte(`[{"type":"user_message","text":"hi"}]`)
	bad := protocol.AgentMovePart{Name: protocol.AgentMovePartTimeline, Size: int64(len(body)), SHA256: strings.Repeat("0", 64)}
	if err := cl.UploadMovePart(ctx, "mv-integrity", bad, bytes.NewReader(body), nil); err == nil || !strings.Contains(err.Error(), "integrity") {
		t.Fatalf("corrupt part: %v", err)
	}
	if _, err := os.Stat(filepath.Join(d.moveStagingDir("mv-integrity"), protocol.AgentMovePartTimeline)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a corrupt part was kept: %v", err)
	}
	unknown := protocol.AgentMovePart{Name: "../escape", Size: 1, SHA256: strings.Repeat("0", 64)}
	if err := cl.UploadMovePart(ctx, "mv-integrity", unknown, bytes.NewReader([]byte("x")), nil); err == nil || !strings.Contains(err.Error(), "unknown move part") {
		t.Fatalf("unknown part: %v", err)
	}
	if _, err := d.importAgent(ctx, protocol.AgentImportRequest{CopyID: "mv-integrity", Parts: []protocol.AgentMovePart{bad}}); err == nil {
		t.Fatal("import of a package with a missing part succeeded")
	}
}

func TestAgentMoveProposalIsWithdrawnByAMessage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	ag, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.agents.ProposeMove(ag.ID, protocol.AgentMoveProposal{HostID: "h1", HostName: "Build Server", Mode: protocol.AgentMoveModeMove}); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.agents.Get(ag.ID); got.MoveProposal == nil || got.MoveProposal.HostName != "Build Server" {
		t.Fatalf("proposal %+v", got.MoveProposal)
	}
	if err := cl.DismissAgentMoveProposal(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.agents.Get(ag.ID); got.MoveProposal != nil {
		t.Fatal("dismissed proposal kept")
	}
	if _, err := d.agents.ProposeMove(ag.ID, protocol.AgentMoveProposal{HostID: "h1", Mode: protocol.AgentMoveModeCopy}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "actually stay here"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.agents.Get(ag.ID); got.MoveProposal != nil {
		t.Fatal("a message did not withdraw the proposal")
	}
}
