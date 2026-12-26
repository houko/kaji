//go:build !js

package mcp

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gated is a provider whose turns last until the test ends them, by the text of their prompt.
type gated struct {
	mu      sync.Mutex
	running map[string]chan struct{}
}

func (g *gated) ID() string { return "gated" }
func (g *gated) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "gated", Status: protocol.ProviderStatusReady, Enabled: true}
}
func (g *gated) Capabilities() protocol.AgentCapabilityFlags { return protocol.AgentCapabilityFlags{} }
func (g *gated) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (g *gated) RunTurn(ctx context.Context, r providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	name, ok := strings.CutPrefix(r.Prompt, "part ")
	if !ok {
		return providers.TurnResult{LastText: "noted"}, nil
	}
	end := make(chan struct{})
	g.mu.Lock()
	g.running[name] = end
	g.mu.Unlock()
	select {
	case <-end:
	case <-ctx.Done():
	}
	return providers.TurnResult{LastText: "did " + name}, ctx.Err()
}
func (g *gated) at() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.running)
}
func (g *gated) finish(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for name, end := range g.running {
		if n--; n < 0 {
			return
		}
		close(end)
		delete(g.running, name)
	}
}

// worktreeOps creates workspaces the session manager can use.
type worktreeOps struct {
	*fakeOps
	st  *store.Store
	dir string
}

func (o worktreeOps) CreateWorkspace(_ context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	ws, err := o.st.SaveWorkspace(protocol.Workspace{ID: "ws-" + req.BranchName, ProjectID: req.ProjectID, Title: req.Title, Cwd: o.dir, Branch: req.BranchName})
	return protocol.CreateWorkspaceResponse{Workspace: ws}, err
}

func TestSwarmGrowsAndShrinksWithWorkAndLoad(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	g := &gated{running: map[string]chan struct{}{}}
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(g)
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "base"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s", out)
		}
	}
	// The machine has 10 cores; others use some of them and every worker one.
	var mu sync.Mutex
	others, idle := 0.0, false // idle is a CPU reading that does not show the workers yet
	cfg := protocol.DaemonConfig{SwarmMaxLoad: 80}
	setOthers := func(v float64) { mu.Lock(); others = v; mu.Unlock() }
	status := func(context.Context) protocol.MachineStatus {
		mu.Lock()
		defer mu.Unlock()
		busy := others
		if !idle {
			busy += float64(g.at())
		}
		return machine(10, busy*10, 0, g.at(), 64)
	}
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{Ops: worktreeOps{&fakeOps{}, st, dir}, MachineStatus: status, Config: func() protocol.DaemonConfig { mu.Lock(); defer mu.Unlock(); return cfg }})
	t.Cleanup(srv.Close)
	srv.swarms.recheck, srv.swarms.warmUp = 10*time.Millisecond, 50*time.Millisecond
	srv.ResumeSwarms()

	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-lead", ProjectID: "proj", Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-lead", Cwd: dir, Config: protocol.SessionConfig{Provider: "gated", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, lead.ID)
	tasks := func(from, to int) (out []map[string]any) {
		for i := from; i < to; i++ {
			out = append(out, map[string]any{"title": fmt.Sprintf("Part %d", i), "prompt": fmt.Sprintf("part %d", i)})
		}
		return out
	}
	settle := func(what string, want int) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for g.at() != want {
			if time.Now().After(deadline) {
				t.Fatalf("%s: %d workers run, want %d", what, g.at(), want)
			}
			time.Sleep(5 * time.Millisecond)
		}
		// Nothing more starts over several looks at the hosts.
		time.Sleep(150 * time.Millisecond)
		if n := g.at(); n != want {
			t.Fatalf("%s: %d workers run, want %d to stay", what, n, want)
		}
	}
	type progress struct {
		Queued, Done, Canceled int
		Running                []string
	}

	setOthers(3)
	var res struct {
		Workers []swarmWorkerResult
		Queued  int
	}
	call(t, cs, "swarm", map[string]any{"tasks": tasks(0, 20)}, &res)
	if len(res.Workers) != 5 || res.Queued != 15 {
		t.Fatalf("%d started, %d queued", len(res.Workers), res.Queued)
	}
	settle("three cores taken by others", 5)
	setOthers(0)
	settle("the machine is free", 8)
	setOthers(9)
	settle("busy again: nobody is stopped", 8)
	g.finish(6)
	settle("still busy: the finished ones are not replaced", 2)
	g.finish(2)
	settle("one always goes on", 1)
	setOthers(0)
	settle("free again", 8)

	var now progress
	call(t, cs, "update_swarm", map[string]any{"maxWorkers": 2}, &now)
	if now.Done != 8 || now.Queued != 4 || len(now.Running) != 8 {
		t.Fatalf("%+v", now)
	}
	g.finish(7)
	settle("capped at two", 2)
	call(t, cs, "update_swarm", map[string]any{"cancelQueue": true, "add": tasks(20, 23), "maxWorkers": 0}, &now)
	if now.Canceled != 3 {
		t.Fatalf("%+v", now)
	}
	settle("the added tasks", 5)
	g.finish(5)
	settle("the queue is empty", 0)
	deadline := time.Now().Add(10 * time.Second)
	for {
		tl, err := am.FetchTimeline(protocol.FetchTimelineRequest{SessionID: lead.ID, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		if len(tl.Rows) > 0 {
			if got := tl.Rows[0].Item.Detail.Output; !strings.Contains(got, "All 20 sessions") || !strings.Contains(got, "(Part 22) finished") || strings.Contains(got, "(Part 19)") {
				t.Fatalf("the lead heard %q", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the lead heard nothing")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if res, err := srv.updateSwarm(lead.ID, swarmUpdateInput{}); err == nil {
		t.Fatalf("the swarm is over, but %+v", res)
	}

	srv.swarms.mu.Lock()
	for _, on := range srv.swarms.recent {
		if len(on) > 0 {
			t.Errorf("workers still count after their end: %v", on)
		}
	}
	srv.swarms.mu.Unlock()

	// Short tasks: workers that ended do not count as warming up, so the next ones take their place at once.
	srv.swarms.mu.Lock()
	srv.swarms.warmUp = swarmWarmUp
	srv.swarms.mu.Unlock()
	mu.Lock()
	idle = true
	mu.Unlock()
	call(t, cs, "swarm", map[string]any{"tasks": tasks(30, 50)}, &res)
	settle("a new swarm", 8)
	g.finish(3)
	settle("three of them replaced", 8)
	g.finish(8)
	settle("all of them replaced", 8)
	g.finish(7)
	settle("the last short tasks", 2)
	g.finish(2)
	settle("the short tasks are done", 0)

	// On a computer with room for all, the user's limits hold, and the lead cannot raise them.
	configure := func(edit func()) { mu.Lock(); edit(); mu.Unlock() }
	configure(func() { cfg.SwarmMaxLoad = 1000 })
	refused := func(name string, args map[string]any, want string) {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if text := res.Content[0].(*sdkmcp.TextContent).Text; !res.IsError || !strings.Contains(text, want) {
			t.Fatalf("%s: error %v, %q does not say %q", name, res.IsError, text, want)
		}
	}
	refused("swarm", map[string]any{"tasks": tasks(100, 133)}, "kaji daemon config set swarm_max_tasks 33")
	refused("swarm", map[string]any{"tasks": tasks(100, 301)}, "200 is the most")
	refused("swarm", map[string]any{"tasks": tasks(100, 120), "maxWorkers": 9}, "kaji daemon config set swarm_max_workers 9")
	var limits struct{ MaxTasks, MaxWorkers int }
	call(t, cs, "swarm", map[string]any{"tasks": tasks(100, 132)}, &limits)
	if limits.MaxTasks != 32 || limits.MaxWorkers != 8 {
		t.Fatalf("%+v", limits)
	}
	settle("the default limit", 8)
	refused("update_swarm", map[string]any{"add": tasks(132, 133)}, "swarm_max_tasks 33")
	refused("update_swarm", map[string]any{"maxWorkers": 9}, "swarm_max_workers 9")
	configure(func() { cfg.SwarmMaxTasks, cfg.SwarmMaxWorkers = 40, 12 })
	settle("the user raised it", 12)
	call(t, cs, "update_swarm", map[string]any{"add": tasks(132, 133), "maxWorkers": 11}, &limits)
	if limits.MaxTasks != 40 || limits.MaxWorkers != 11 {
		t.Fatalf("%+v", limits)
	}
	configure(func() { cfg.SwarmMaxWorkers = 3 })
	g.finish(11)
	settle("the user lowered it", 3)
}
