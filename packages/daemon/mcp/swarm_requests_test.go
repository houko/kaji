//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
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

// steered is a provider whose turns last until the test ends them, by the part their prompt names last, which is the same when a worker goes on.
type steered struct {
	gated
	turns []steeredTurn
	ends  map[string]chan error
	asks  map[string]bool
}

type steeredTurn struct{ name, session, prompt string }

func (g *steered) RunTurn(ctx context.Context, r providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	i := strings.LastIndex(r.Prompt, "part ")
	if i < 0 {
		return providers.TurnResult{LastText: "noted"}, nil
	}
	name, _, _ := strings.Cut(r.Prompt[i+len("part "):], "\n")
	end := make(chan error, 1)
	g.mu.Lock()
	g.turns = append(g.turns, steeredTurn{name, r.SessionID, r.Prompt})
	g.ends[name] = end
	ask := g.asks[name]
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		if g.ends[name] == end {
			delete(g.ends, name)
		}
		g.mu.Unlock()
	}()
	if ask {
		if _, err := r.AskPermission(ctx, protocol.SessionPermissionRequest{ToolName: "Bash"}); err != nil {
			return providers.TurnResult{}, err
		}
	}
	select {
	case err := <-end:
		return providers.TurnResult{LastText: "did " + name}, err
	case <-ctx.Done():
		return providers.TurnResult{}, ctx.Err()
	}
}

func (g *steered) working() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := []string{}
	for name := range g.ends {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func (g *steered) turnsOf(name string) (out []steeredTurn) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, t := range g.turns {
		if t.name == name {
			out = append(out, t)
		}
	}
	return out
}

func (g *steered) end(name string, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ends[name] <- err
}

// farMachine is a connected host that creates workers which work until the test ends them.
type farMachine struct {
	id, name string
	load     protocol.HostLoad
	old      bool // its daemon knows nothing of labels
}

type farMachines struct {
	mu       sync.Mutex
	hosts    []*farMachine
	offline  map[string]bool
	sessions map[string]*protocol.SessionSnapshot // by host and title
	sent     map[string][]string                  // prompts, by session
}

func (f *farMachines) IsLocal(id string) bool { return id == "" }
func (f *farMachines) ListHosts() (out []protocol.ConnectedHost, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range f.hosts {
		status := "online"
		if f.offline[h.id] {
			status = "offline"
		}
		out = append(out, protocol.ConnectedHost{ServerID: h.id, Name: h.name, Status: status})
	}
	return out, nil
}

func (f *farMachines) Call(_ context.Context, serverID, msg string, req, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.IndexFunc(f.hosts, func(h *farMachine) bool { return h.id == serverID })
	if i < 0 || f.offline[serverID] {
		return errors.New("connected host is not online")
	}
	h := f.hosts[i]
	var res any
	switch msg {
	case protocol.MsgMachineStatusReq:
		n := 0
		for key, s := range f.sessions {
			if strings.HasPrefix(key, h.name+"/") && s.Status == protocol.SessionStatusRunning {
				n++
			}
		}
		res = machine(4, 0, 0, n, 64)
	case protocol.MsgHostLoadReq:
		if h.old {
			return fmt.Errorf("unsupported RPC %q", msg)
		}
		res = h.load
	case protocol.MsgSessionImportPreflightReq:
		res = protocol.SessionImportPreflightResponse{ProjectID: "far-proj"}
	case protocol.MsgProvidersListReq:
		res = []protocol.ProviderSnapshotEntry{{Provider: "steered", Status: protocol.ProviderStatusReady, Enabled: true}}
	case protocol.MsgCreateWorkspaceReq:
		r := req.(protocol.CreateWorkspaceRequest)
		res = protocol.CreateWorkspaceResponse{Workspace: protocol.Workspace{ID: "ws-far", Branch: r.BranchName}}
	case protocol.MsgCreateSessionReq:
		r := req.(protocol.CreateSessionRequest)
		f.sessions[h.name+"/"+r.Config.Title] = &protocol.SessionSnapshot{ID: r.SessionID, Title: r.Config.Title, Status: protocol.SessionStatusRunning, ActiveTurnID: "t"}
		f.sent[r.SessionID] = []string{r.Prompt}
		return nil
	case protocol.MsgSendSessionMsgReq:
		r := req.(protocol.SendSessionMessageRequest)
		f.sent[r.SessionID] = append(f.sent[r.SessionID], r.Text)
		for _, s := range f.sessions {
			if s.ID == r.SessionID {
				s.Status, s.ActiveTurnID, s.LastError = protocol.SessionStatusRunning, "t", ""
			}
		}
		return nil
	case protocol.MsgWaitForFinishReq:
		r := req.(protocol.WaitForFinishRequest)
		for _, s := range f.sessions {
			if s.ID == r.SessionID {
				time.Sleep(time.Millisecond)
				res = protocol.WaitForFinishResponse{Session: *s, TimedOut: s.Status == protocol.SessionStatusRunning, LastMessage: "far work"}
			}
		}
	default:
		return fmt.Errorf("unsupported RPC %q", msg)
	}
	b, err := json.Marshal(res)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (f *farMachines) ImportProject(context.Context, string, string) (string, error) {
	return "", errors.New("the fake hosts have the project")
}

func (f *farMachines) working() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for key, s := range f.sessions {
		if s.Status == protocol.SessionStatusRunning {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

// swarmBench is a daemon with one lead whose swarms the test steers.
type swarmBench struct {
	t     *testing.T
	st    *store.Store
	am    *session.Manager
	srv   *Server
	g     *steered
	far   *farMachines
	lead  string
	cs    *sdkmcp.ClientSession
	mu    sync.Mutex
	cores int
	load  protocol.HostLoad
}

func newSwarmBench(t *testing.T, cores int, hosts ...*farMachine) *swarmBench {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	b := &swarmBench{t: t, st: st, cores: cores, g: &steered{ends: map[string]chan error{}, asks: map[string]bool{}}}
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(steeredProvider{b.g})
	if b.am, err = session.NewManager(st, reg); err != nil {
		t.Fatal(err)
	}
	b.am.SetSwarmRetryDelay(20 * time.Millisecond)
	dir, origin := t.TempDir(), t.TempDir()
	for _, args := range [][]string{{"-C", origin, "init", "-q", "--bare"}, {"-C", dir, "init", "-q"}, {"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "base"}, {"-C", dir, "remote", "add", "origin", origin}, {"-C", dir, "push", "-q", "origin", "HEAD:refs/heads/main"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", args, out)
		}
	}
	// A worker takes the core each session counts for; requests are what is beyond that.
	status := func(context.Context) protocol.MachineStatus {
		b.mu.Lock()
		defer b.mu.Unlock()
		return machine(b.cores, 0, 0, b.running(), 64)
	}
	load := func(context.Context) protocol.HostLoad { b.mu.Lock(); defer b.mu.Unlock(); return b.load }
	b.srv = NewServer(st, b.am, git.NewService(), ExtendedDeps{Ops: worktreeOps{&fakeOps{}, st, dir}, MachineStatus: status, HostLoad: load, Config: func() protocol.DaemonConfig { return protocol.DaemonConfig{SwarmMaxLoad: 100} }})
	t.Cleanup(b.srv.Close)
	b.srv.swarms.recheck, b.srv.swarms.warmUp, b.srv.swarms.patience = 10*time.Millisecond, 50*time.Millisecond, 300*time.Millisecond
	if len(hosts) > 0 {
		b.far = &farMachines{hosts: hosts, offline: map[string]bool{}, sessions: map[string]*protocol.SessionSnapshot{}, sent: map[string][]string{}}
		b.srv.SetRemoteHosts(b.far)
		b.am.SetRemoteSessions(b.far)
	}
	b.srv.ResumeSwarms()
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-lead", ProjectID: "proj", Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	lead, err := b.am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-lead", Cwd: dir, Config: protocol.SessionConfig{Provider: "steered", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	b.lead, b.cs = lead.ID, connect(t, b.srv, lead.ID)
	return b
}

// steeredProvider gives the steered provider its own name.
type steeredProvider struct{ *steered }

func (steeredProvider) ID() string { return "steered" }
func (steeredProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "steered", Status: protocol.ProviderStatusReady, Enabled: true}
}

func part(name string, more map[string]any) map[string]any {
	out := map[string]any{"title": name, "prompt": "part " + name}
	for k, v := range more {
		out[k] = v
	}
	return out
}

// running counts the workers at work the way the daemon does.
func (b *swarmBench) running() (n int) {
	for _, s := range b.am.List("", false) {
		if s.Status == protocol.SessionStatusRunning && s.ID != b.lead {
			n++
		}
	}
	return n
}

func (b *swarmBench) swarm(args map[string]any, tasks ...map[string]any) {
	b.t.Helper()
	in := map[string]any{"tasks": tasks}
	for k, v := range args {
		in[k] = v
	}
	call(b.t, b.cs, "swarm", in, nil)
}

// refuse checks that a swarm with these tasks and one that is fine does not start.
func (b *swarmBench) refuse(want string, args map[string]any, tasks ...map[string]any) {
	b.t.Helper()
	in := map[string]any{"tasks": append(tasks, part("fine", nil))}
	for k, v := range args {
		in[k] = v
	}
	res, err := b.cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "swarm", Arguments: in})
	if err != nil {
		b.t.Fatal(err)
	}
	if text := res.Content[0].(*sdkmcp.TextContent).Text; !res.IsError || !strings.Contains(text, want) {
		b.t.Fatalf("error %v, %q does not say %q", res.IsError, text, want)
	}
}

func (b *swarmBench) until(what string, ok func() bool) {
	b.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(3 * time.Millisecond) {
		if time.Now().After(deadline) {
			b.t.Fatalf("timed out: %s; working %v; log:\n%s", what, b.g.working(), strings.Join(b.log(), "\n"))
		}
	}
}

// works waits until exactly these tasks have a worker at work here, and checks that it stays so over several looks.
func (b *swarmBench) works(names ...string) {
	b.t.Helper()
	slices.Sort(names)
	b.until(fmt.Sprintf("%v at work", names), func() bool { return slices.Equal(b.g.working(), names) })
	time.Sleep(120 * time.Millisecond)
	if got := b.g.working(); !slices.Equal(got, names) {
		b.t.Fatalf("at work: %v, want %v to stay; log:\n%s", got, names, strings.Join(b.log(), "\n"))
	}
}

// log is the swarm log, oldest first, as "title kind detail".
func (b *swarmBench) log() (out []string) {
	b.t.Helper()
	events, err := b.st.ListSwarmEvents(protocol.SwarmEventsRequest{Limit: 200})
	if err != nil {
		b.t.Fatal(err)
	}
	slices.Reverse(events)
	for _, e := range events {
		out = append(out, fmt.Sprintf("%s %s %s", e.Title, e.Kind, e.Detail))
	}
	return out
}

func (b *swarmBench) kinds(title string) string {
	b.t.Helper()
	events, err := b.st.ListSwarmEvents(protocol.SwarmEventsRequest{Limit: 200})
	if err != nil {
		b.t.Fatal(err)
	}
	slices.Reverse(events)
	var out []string
	for _, e := range events {
		if e.Title == title {
			out = append(out, string(e.Kind))
		}
	}
	return strings.Join(out, " ")
}

// heard returns what the lead was told so far.
func (b *swarmBench) heard() string {
	b.t.Helper()
	tl, err := b.am.FetchTimeline(protocol.FetchTimelineRequest{SessionID: b.lead, Limit: 100})
	if err != nil {
		b.t.Fatal(err)
	}
	var out strings.Builder
	for _, r := range tl.Rows {
		if r.Item.Detail != nil {
			out.WriteString(r.Item.Detail.Output + "\n")
		}
	}
	return out.String()
}

func (b *swarmBench) waiting() map[string]string {
	b.t.Helper()
	var now swarmStatus
	call(b.t, b.cs, "update_swarm", map[string]any{}, &now)
	out := map[string]string{}
	for _, w := range now.Waiting {
		out[w.Title] = w.Reason
	}
	return out
}

func TestSwarmPlacesByLabelsAndTaints(t *testing.T) {
	gpu := &farMachine{id: "kaji-gpu", name: "gpu", load: protocol.HostLoad{Caps: protocol.PlacementConfig{Labels: map[string]string{"os": "linux", "gpu": "yes"}, Taints: []string{"dedicated=ml"}}}}
	mac := &farMachine{id: "kaji-mac", name: "mac", load: protocol.HostLoad{Caps: protocol.PlacementConfig{Labels: map[string]string{"os": "darwin"}}}}
	off := &farMachine{id: "kaji-off", name: "off", load: protocol.HostLoad{Reason: protocol.PlacementOff, Caps: protocol.PlacementConfig{Labels: map[string]string{"os": "plan9"}}}}
	old := &farMachine{id: "kaji-old", name: "old", old: true}
	b := newSwarmBench(t, 1, gpu, mac, off, old)
	b.load.Caps.Labels = map[string]string{"os": "linux"}

	sel := func(k, v string) map[string]any { return map[string]any{"nodeSelector": map[string]string{k: v}} }
	b.refuse("lacks the label os=beos", nil, part("a", sel("os", "beos")))
	b.refuse("does not tolerate its taint dedicated=ml", nil, part("a", sel("gpu", "yes")))
	b.refuse("off: it takes no placed work", nil, part("a", sel("os", "plan9")))
	b.refuse("host mac cannot take workers: it lacks the label os=linux", nil, part("a", map[string]any{"host": "mac", "nodeSelector": map[string]string{"os": "linux"}}))
	if n := len(b.log()); n != 0 {
		t.Fatalf("a refused swarm left %v", b.log())
	}

	b.swarm(nil,
		part("gpu work", map[string]any{"nodeSelector": map[string]string{"gpu": "yes"}, "tolerations": []string{"dedicated"}}),
		part("on mac", sel("os", "darwin")),
		part("named off", map[string]any{"host": "off", "nodeSelector": map[string]string{"os": "plan9"}}),
		part("named gpu", map[string]any{"host": "gpu"}),
		part("anywhere 1", nil), part("anywhere 2", nil), part("anywhere 3", nil), part("anywhere 4", nil))
	b.until("everything to start", func() bool { return len(b.g.working())+len(b.far.working()) == 8 })
	got := b.far.working()
	for _, want := range []string{"gpu/gpu work", "mac/on mac", "off/named off", "gpu/named gpu"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s is not among %v", want, got)
		}
	}
	oldHas := 0
	for _, w := range got {
		if strings.Contains(w, "anywhere") && (strings.HasPrefix(w, "gpu/") || strings.HasPrefix(w, "off/")) {
			t.Errorf("a host with a taint or without placement got %s", w)
		}
		if strings.HasPrefix(w, "old/") {
			oldHas++
		}
	}
	if oldHas == 0 {
		t.Errorf("the host too old for labels got nothing: %v", got)
	}
}

func TestSwarmTaskNothingMatchesWaitsAndFails(t *testing.T) {
	b := newSwarmBench(t, 4)
	b.load.Caps.Labels = map[string]string{"gpu": "yes"}
	b.swarm(nil, part("a", nil), part("c", nil))
	b.works("a", "c")
	b.g.end("c", nil)
	call(t, b.cs, "update_swarm", map[string]any{"add": []map[string]any{part("b", map[string]any{"nodeSelector": map[string]string{"gpu": "no"}})}}, nil)
	b.until("b to wait", func() bool { return strings.Contains(b.waiting()["b"], "lacks the label gpu=no") })
	// Without other workers it still does not go to a host that does not match.
	b.g.end("a", nil)
	b.until("b to fail", func() bool { return b.kinds("b") == "queued waiting failed" })
	b.until("the lead to hear", func() bool { return strings.Contains(b.heard(), "lacks the label gpu=no") })
	if len(b.g.turnsOf("b")) != 0 {
		t.Fatal("b ran on a host that does not match")
	}
}

func TestSwarmOrdersByPriorityAndFitsRequests(t *testing.T) {
	b := newSwarmBench(t, 4)
	b.refuse("priority must be -100 to 100", nil, part("a", map[string]any{"priority": 101}))
	b.refuse("cpu must be", nil, part("a", map[string]any{"cpu": -1}))
	b.refuse("nodeSelector", nil, part("a", map[string]any{"nodeSelector": map[string]string{"": "x"}}))
	b.refuse("tolerations", nil, part("a", map[string]any{"tolerations": []string{"a b"}}))
	b.refuse("preempt needs a priority", nil, part("a", map[string]any{"preempt": true, "priority": -100}))
	b.refuse("retries must be 0 to 5", map[string]any{"retries": 6}, part("a", nil))

	b.swarm(nil, part("low", map[string]any{"priority": -1}), part("plain", nil), part("large", map[string]any{"cpu": 3, "priority": 5}), part("huge", map[string]any{"cpu": 4, "priority": 4}))
	// The large one starts first, the next in line does not fit, and a smaller one takes what is left.
	b.works("large", "plain")
	if w := b.waiting(); len(w) != 2 || w["huge"] != "No host that can take it has room." || w["low"] == "" {
		t.Fatalf("waiting: %v", w)
	}
	b.g.end("plain", nil)
	b.works("large", "low")
	b.g.end("large", nil)
	b.g.end("low", nil)
	b.works("huge")
	b.g.end("huge", nil)
	b.until("the end", func() bool { return strings.Contains(b.heard(), "All 4 sessions") })
	for _, want := range []string{"huge", "low"} {
		if got := b.kinds(want); got != "queued waiting started finished" {
			t.Errorf("%s: %s", want, got)
		}
	}
}

func TestSwarmWorkerGoesOnAfterErrors(t *testing.T) {
	b := newSwarmBench(t, 4)
	b.swarm(nil, part("a", nil), part("b", nil))
	b.works("a", "b")
	b.g.end("a", errors.New("connection reset"))
	b.until("a second try", func() bool { return len(b.g.turnsOf("a")) == 2 })
	turns := b.g.turnsOf("a")
	if turns[0].session != turns[1].session || !strings.Contains(turns[1].prompt, "ended with an error") {
		t.Fatalf("turns: %+v", turns)
	}
	b.works("a", "b")
	if h := b.heard(); h != "" {
		t.Fatalf("the lead heard of an error that was tried again: %s", h)
	}
	b.g.end("a", nil)
	b.until("a to finish", func() bool {
		return b.kinds("a") == "queued started retry resumed finished" || b.kinds("a") == "queued started retry waiting resumed finished"
	})
	b.g.end("b", nil)
	b.until("the end", func() bool { return strings.Contains(b.heard(), "All 2 sessions") })
}

func TestSwarmRetriesAreUsedUp(t *testing.T) {
	b := newSwarmBench(t, 4)
	b.swarm(map[string]any{"retries": 1}, part("a", nil), part("b", nil))
	for i := range 2 {
		b.until("a turn", func() bool { return len(b.g.turnsOf("a")) == i+1 && slices.Contains(b.g.working(), "a") })
		b.g.end("a", errors.New("connection reset"))
	}
	b.until("the lead to hear", func() bool { return strings.Contains(b.heard(), "errored") })
	// It hears of the error at once, although b still works.
	if h := b.heard(); !strings.Contains(h, "Kaji tried it 2 times.") {
		t.Fatalf("heard %q", h)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(b.g.turnsOf("a")); n != 2 {
		t.Fatalf("%d turns", n)
	}
}

func TestSwarmPreemptsTheLeastUrgentWorker(t *testing.T) {
	b := newSwarmBench(t, 3)
	b.g.asks["asking"] = true
	b.swarm(nil, part("asking", map[string]any{"priority": -9}), part("older", map[string]any{"priority": -5}), part("steady", nil))
	b.works("asking", "older", "steady")
	b.until("the question", func() bool {
		s, _ := b.am.Get(b.g.turnsOf("asking")[0].session)
		return len(s.PendingPermissions) == 1
	})

	// Neither a task without the flag nor one of equal priority pauses anybody.
	add := func(tasks ...map[string]any) {
		t.Helper()
		call(t, b.cs, "update_swarm", map[string]any{"add": tasks}, nil)
	}
	add(part("patient", map[string]any{"priority": 1}), part("equal", map[string]any{"priority": -9, "preempt": true}))
	b.works("asking", "older", "steady")
	add(part("urgent", map[string]any{"priority": 9, "preempt": true}))
	// The one with a question is spared, the older one goes on once there is room and is not reported.
	b.works("asking", "steady", "urgent")
	if got := b.kinds("older"); !strings.HasPrefix(got, "queued started preempted") {
		t.Fatalf("older: %s", got)
	}
	if h := b.heard(); strings.Contains(h, "errored") || strings.Contains(h, "canceled") {
		t.Fatalf("the lead heard of the pause: %s", h)
	}
	b.g.end("urgent", nil)
	b.works("asking", "patient", "steady")
	b.g.end("patient", nil)
	b.works("asking", "older", "steady")
	turns := b.g.turnsOf("older")
	if len(turns) != 2 || turns[0].session != turns[1].session || !strings.Contains(turns[1].prompt, "paused you") {
		t.Fatalf("turns: %+v", turns)
	}
	b.g.end("older", nil)
	b.until("older to finish", func() bool { return strings.HasSuffix(b.kinds("older"), "resumed finished") })
}

func TestSwarmPreemptsOnlyWhenThatMakesRoom(t *testing.T) {
	b := newSwarmBench(t, 4)
	b.swarm(nil, part("a", nil), part("b", nil), part("c", nil), part("d", nil))
	b.works("a", "b", "c", "d")
	call(t, b.cs, "update_swarm", map[string]any{"add": []map[string]any{part("large", map[string]any{"cpu": 3, "priority": 9, "preempt": true})}}, nil)
	b.works("a", "b", "c", "d")
	// The worker limit is room too, and a lower one never stops anybody by itself.
	call(t, b.cs, "update_swarm", map[string]any{"cancelQueue": true, "maxWorkers": 2}, nil)
	b.works("a", "b", "c", "d")
	call(t, b.cs, "update_swarm", map[string]any{"add": []map[string]any{part("urgent", map[string]any{"priority": 9, "preempt": true})}}, nil)
	b.works("a", "b", "c", "d")
	b.g.end("a", nil)
	b.g.end("b", nil)
	b.until("urgent to start", func() bool { return slices.Contains(b.g.working(), "urgent") })
	b.until("two at work", func() bool { return len(b.g.working()) == 2 })
}

func TestSwarmRetriesARemoteWorkerInItsSession(t *testing.T) {
	far := &farMachine{id: "kaji-far", name: "far", load: protocol.HostLoad{Caps: protocol.PlacementConfig{Labels: map[string]string{"gpu": "yes"}}}}
	b := newSwarmBench(t, 4, far)
	b.swarm(nil, part("a", map[string]any{"nodeSelector": map[string]string{"gpu": "yes"}}), part("b", map[string]any{"host": "local"}))
	b.works("b")
	b.g.end("b", nil)
	b.until("a to start", func() bool { return slices.Equal(b.far.working(), []string{"far/a"}) })
	set := func(status protocol.SessionStatus, lastError string) (id string) {
		b.far.mu.Lock()
		defer b.far.mu.Unlock()
		s := b.far.sessions["far/a"]
		s.Status, s.ActiveTurnID, s.LastError = status, "", lastError
		return s.ID
	}
	id := set(protocol.SessionStatusError, "connection reset")
	b.until("a second try", func() bool { b.far.mu.Lock(); defer b.far.mu.Unlock(); return len(b.far.sent[id]) == 2 })
	b.until("it to be resumed", func() bool { return strings.HasSuffix(b.kinds("a"), "resumed") })
	b.srv.swarms.mu.Lock()
	recent := len(b.srv.swarms.recent["kaji-far"])
	b.srv.swarms.mu.Unlock()
	if recent > 1 {
		t.Errorf("%d workers warm up", recent)
	}
	set(protocol.SessionStatusIdle, "")
	b.until("the end", func() bool { return strings.Contains(b.heard(), "far work") })
	if len(b.g.turnsOf("a")) != 0 {
		t.Fatal("it ran here too")
	}
}
