//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// committer is a scripted session that commits the file its prompt names ("write <file>").
type committer struct{}

func (committer) ID() string { return "committer" }
func (committer) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "committer", Status: protocol.ProviderStatusReady, Enabled: true}
}
func (committer) Capabilities() protocol.AgentCapabilityFlags { return protocol.AgentCapabilityFlags{} }
func (committer) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (committer) RunTurn(_ context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if strings.HasPrefix(r.SessionID, "metadata-") {
		return providers.TurnResult{}, errors.New("metadata turns are not scripted")
	}
	text := "noted"
	if file, ok := strings.CutPrefix(r.Prompt, "write "); ok {
		if err := os.WriteFile(filepath.Join(r.Cwd, file), []byte(file), 0o644); err != nil {
			return providers.TurnResult{}, err
		}
		for _, args := range [][]string{{"add", file}, {"-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-qm", "add " + file}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = r.Cwd
			if out, err := cmd.CombinedOutput(); err != nil {
				return providers.TurnResult{}, errors.New(string(out))
			}
		}
		text = "wrote " + file
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

type swarmReply struct {
	BaseCommit string `json:"baseCommit"`
	Workers    []struct {
		SessionID, ServerID, Host, WorkspaceID, Branch, Error string
	} `json:"workers"`
	Hosts []struct {
		Host, Load, Skipped string
		Workers             int
	} `json:"hosts"`
	Queued  int    `json:"queued"`
	Warning string `json:"warning"`
}

// liftLoadCap lets a swarm use this computer whatever else runs on it.
func liftLoadCap(t *testing.T, d *Daemon) {
	t.Helper()
	if _, err := d.cfgMgr.UpdateConfig(func(cfg *protocol.DaemonConfig) { cfg.SwarmMaxLoad = 1_000_000 }); err != nil {
		t.Fatal(err)
	}
}

func callSwarm(t *testing.T, d *Daemon, caller string, tasks ...map[string]any) (swarmReply, string) {
	t.Helper()
	return callSwarmWith(t, d, caller, map[string]any{"tasks": tasks})
}

func callSwarmWith(t *testing.T, d *Daemon, caller string, args map[string]any) (swarmReply, string) {
	t.Helper()
	ctx := context.Background()
	st, ct := sdkmcp.NewInMemoryTransports()
	if _, err := d.mcp.SessionServer(caller).Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "swarm", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*sdkmcp.TextContent).Text
	if res.IsError {
		return swarmReply{}, text
	}
	var out swarmReply
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%v in %s", err, text)
	}
	return out, ""
}

// leadHeard returns the messages about finished sessions in the lead's conversation.
func leadHeard(t *testing.T, d *Daemon, lead string) []string {
	t.Helper()
	tl, err := d.sessions.FetchTimeline(protocol.FetchTimelineRequest{SessionID: lead, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range tl.Rows {
		if r.Item.ToolName == "session_finished" || r.Item.ToolName == "session_errored" {
			out = append(out, r.Item.Detail.Output)
		}
	}
	return out
}

func TestSwarmAcrossTwoDaemons(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	f := newMoveFixture(t, ctx, true)
	f.src.providers.Register(committer{})
	f.dst.providers.Register(committer{})
	liftLoadCap(t, f.src)
	lead, err := f.srcCli.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: f.session.WorkspaceID, Cwd: f.srcRepo, Config: protocol.SessionConfig{Provider: "committer", Mode: "full-access", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	task := func(file, host string) map[string]any {
		return map[string]any{"title": "Add " + file, "prompt": "write " + file, "host": host}
	}

	// An unpushed commit cannot be built on elsewhere.
	if _, msg := callSwarm(t, f.src, lead.ID, task("a.txt", ""), task("b.txt", "Build Server")); !strings.Contains(msg, "not pushed") {
		t.Fatalf("unpushed base: %q", msg)
	}
	gitT(t, f.srcRepo, "push", "--quiet", "origin", "feature/retry-invoices")
	head := gitT(t, f.srcRepo, "rev-parse", "HEAD")

	res, msg := callSwarm(t, f.src, lead.ID, task("near.txt", "local"), task("far1.txt", "Build Server"), task("far2.txt", "Build Server"))
	if msg != "" {
		t.Fatal(msg)
	}
	if res.BaseCommit != head || res.Warning == "" || len(res.Workers) != 3 {
		t.Fatalf("%+v", res)
	}
	for i, wantServer := range []string{"", f.dst.cfgMgr.ServerID(), f.dst.cfgMgr.ServerID()} {
		if w := res.Workers[i]; w.Error != "" || w.ServerID != wantServer {
			t.Fatalf("worker %d: %+v", i, w)
		}
	}
	waitFor(t, 60*time.Second, "the results", func() bool { return len(leadHeard(t, f.src, lead.ID)) > 0 })
	heard := leadHeard(t, f.src, lead.ID)
	if len(heard) != 1 {
		t.Fatalf("%d messages, want one: %q", len(heard), heard)
	}
	for i, file := range []string{"near.txt", "far1.txt", "far2.txt"} {
		if !strings.Contains(heard[0], "wrote "+file) || !strings.Contains(heard[0], res.Workers[i].Branch) {
			t.Errorf("the message lacks the result of %s: %s", file, heard[0])
		}
		// Every branch is one commit on top of the base in the lead's own repository, and merges.
		b := res.Workers[i].Branch
		if got := gitT(t, f.srcRepo, "log", "--format=%P %s", b, "^"+head); got != head+" add "+file {
			t.Errorf("branch %s: %q", b, got)
		}
		gitT(t, f.srcRepo, "-c", "user.name=T", "-c", "user.email=t@example.com", "merge", "-q", "--no-edit", b)
	}
	if refs := gitT(t, f.originRemote, "for-each-ref", "--format=%(refname:short)"); strings.Contains(refs, "kaji/") {
		t.Errorf("workers' branches reached origin: %s", refs)
	}

	// Workers get no swarm tool, and each has its own worktree.
	cwds := map[string]bool{f.srcRepo: true}
	for i, d := range []*Daemon{f.src, f.dst, f.dst} {
		w := res.Workers[i]
		snap, ok := d.sessions.Get(w.SessionID)
		if !ok || cwds[snap.Cwd] {
			t.Fatalf("worker %d: %+v", i, snap)
		}
		cwds[snap.Cwd] = true
		for _, name := range d.mcp.ToolNames(w.SessionID) {
			if name == "swarm" || name == "update_swarm" {
				t.Errorf("worker %d can start a swarm", i)
			}
		}
	}
}

func TestSwarmClonesTheRepositoryWhereItIsMissing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	f := newMoveFixture(t, ctx, false)
	f.src.providers.Register(committer{})
	f.dst.providers.Register(committer{})
	liftLoadCap(t, f.src)
	gitT(t, f.srcRepo, "push", "--quiet", "origin", "feature/retry-invoices")
	lead, err := f.srcCli.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: f.session.WorkspaceID, Cwd: f.srcRepo, Config: protocol.SessionConfig{Provider: "committer", Mode: "full-access", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	var tasks []map[string]any
	for _, file := range []string{"far1.txt", "far2.txt"} {
		tasks = append(tasks, map[string]any{"title": "Add " + file, "prompt": "write " + file, "host": "Build Server"})
	}
	res, msg := callSwarm(t, f.src, lead.ID, tasks...)
	if msg != "" {
		t.Fatal(msg)
	}
	for i, w := range res.Workers {
		if w.Error != "" || w.ServerID != f.dst.cfgMgr.ServerID() {
			t.Errorf("worker %d: %+v", i, w)
		}
	}
	if list, err := f.dst.store.ListProjects(); err != nil || len(list) != 1 {
		t.Errorf("projects of the build server: %+v, %v", list, err)
	}
	waitFor(t, 60*time.Second, "the results", func() bool { return len(leadHeard(t, f.src, lead.ID)) > 0 })
}

func TestSwarmFallsBackWhenAHostCannotStartAWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	f := newMoveFixture(t, ctx, true)
	f.src.providers.Register(committer{})
	f.dst.providers.Register(committer{})
	liftLoadCap(t, f.src)
	gitT(t, f.srcRepo, "push", "--quiet", "origin", "feature/retry-invoices")
	// The other host cannot reach origin, so it never gets the commit to start from.
	gitT(t, f.dstRepo, "config", "url./nowhere/.pushInsteadOf", f.originRemote)
	gitT(t, f.dstRepo, "config", "url./nowhere/.insteadOf", f.originRemote)
	lead, err := f.srcCli.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: f.session.WorkspaceID, Cwd: f.srcRepo, Config: protocol.SessionConfig{Provider: "committer", Mode: "full-access", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	var tasks []map[string]any
	for _, n := range []string{"1", "2", "3", "4", "5", "6"} {
		tasks = append(tasks, map[string]any{"title": "Part " + n, "prompt": "write " + n + ".txt"})
	}
	// This one names the broken host and must fail alone.
	tasks = append(tasks, map[string]any{"title": "Pinned", "prompt": "write p.txt", "host": "Build Server"})
	res, msg := callSwarm(t, f.src, lead.ID, tasks...)
	if msg != "" {
		t.Fatal(msg)
	}
	for i, w := range res.Workers {
		if pinned := i == 6; pinned != (w.Error != "") || (!pinned && w.ServerID != "") {
			t.Errorf("worker %d: %+v", i, w)
		}
	}
	waitFor(t, 60*time.Second, "the results", func() bool { return len(leadHeard(t, f.src, lead.ID)) > 0 })
	if heard := leadHeard(t, f.src, lead.ID); len(heard) != 1 || !strings.Contains(heard[0], "All 6 sessions") {
		t.Fatalf("heard %q", heard)
	}
}

func TestSwarmGoesOnAfterADaemonRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := filepath.Join(home, "repo")
	gitT(t, home, "init", "--quiet", "-b", "main", repo)
	gitT(t, repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "--quiet", "--allow-empty", "-m", "base")
	daemonHome := t.TempDir()
	d := startTestDaemon(t, daemonHome)
	liftLoadCap(t, d)
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Cwd: repo})
	if err != nil {
		t.Fatal(err)
	}
	lead, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Cwd: repo, Config: protocol.SessionConfig{Provider: "demo", Mode: "full-access", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	var tasks []map[string]any
	for _, n := range []string{"1", "2", "3"} {
		tasks = append(tasks, map[string]any{"title": "Part " + n, "prompt": "Say hello"})
	}
	res, msg := callSwarmWith(t, d, lead.ID, map[string]any{"tasks": tasks, "maxWorkers": 1})
	if msg != "" || len(res.Workers) != 1 || res.Queued != 2 {
		t.Fatalf("%+v %s", res, msg)
	}
	d.Close()

	d = startTestDaemon(t, daemonHome)
	waitFor(t, 60*time.Second, "the results", func() bool { return len(leadHeard(t, d, lead.ID)) > 0 })
	heard := leadHeard(t, d, lead.ID)
	if len(heard) != 1 || !strings.Contains(heard[0], "All 3 sessions") {
		t.Fatalf("heard %q", heard)
	}
	// Those that started after the restart had pointers on the same canvas.
	if board, err := d.canvases.Get(lead.ID); err != nil || len(board.Whole().Workers) != 3 {
		t.Errorf("the canvas after the restart: %+v, %v", board, err)
	}
}
