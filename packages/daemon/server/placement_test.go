//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/placement"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// placedHost is a daemon with a checkout of the shared origin and a machine load that the test sets.
type placedHost struct {
	*Daemon
	cl      *client.Client
	repo    string
	project protocol.Project
	cpu     atomic.Int64
}

func (h *placedHost) load() protocol.MachineStatus {
	total, free := uint64(32<<30), uint64(28<<30)
	st := protocol.MachineStatus{Cores: 8, MemoryTotal: &total, MemoryAvailable: &free}
	// Unknown until the test sets it. The daemon measures itself while the test prepares, and smoothing would hold the set value back.
	if cpu := float64(h.cpu.Load()); cpu != 0 {
		st.CPUBusyPercent = &cpu
	}
	return st
}

// newPlacedHosts starts two daemons with a checkout of one origin, the first linked to the second. link is the second's ID there.
func newPlacedHosts(t *testing.T, ctx context.Context, maxSessions int) (here, there *placedHost, link string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	origin := filepath.Join(home, "remotes", "shop.git")
	if err := os.MkdirAll(filepath.Dir(origin), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, home, "init", "--quiet", "--bare", "-b", "main", origin)
	start := func(name string) *placedHost {
		h := &placedHost{repo: filepath.Join(home, name, "shop")}
		gitT(t, home, "clone", "--quiet", origin, h.repo)
		gitT(t, h.repo, "config", "user.email", "test@kaji.dev")
		gitT(t, h.repo, "config", "user.name", "Kaji Test")
		if name == "here" {
			gitT(t, h.repo, "commit", "--quiet", "--allow-empty", "-m", "initial")
			gitT(t, h.repo, "push", "--quiet", "origin", "main")
		}
		d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: h.load})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		h.Daemon = d
		h.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
		if h.project, err = h.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: h.repo}); err != nil {
			t.Fatal(err)
		}
		cfg, err := h.cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Placement.MaxSessions = maxSessions
		if _, err := h.cl.SetDaemonConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		return h
	}
	here, there = start("here"), start("there")
	host, err := here.cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: there.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "host link online", func() bool {
		_, _, err := here.conn.links.Client(host.ID)
		return err == nil
	})
	return here, there, host.ID
}

func (h *placedHost) request(prompt string) protocol.CreateWorkspaceRequest {
	return protocol.CreateWorkspaceRequest{ProjectID: h.project.ID, Cwd: h.repo, CreateWorktree: true, InitialSession: &protocol.SessionConfig{Provider: "demo", Mode: "default"}, InitialPrompt: prompt, Placement: &protocol.PlacementRequest{}}
}

// waitsForever keeps the demo agent running, as it waits for a permission.
const waitsForever = "Run shell verification with permission"

func TestPlacementGoesToTheLeastLoadedHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, link := newPlacedHosts(t, ctx, 4)
	here.cpu.Store(70)
	there.cpu.Store(5)
	here.conn.placer.Refresh(ctx)

	req := here.request(waitsForever)
	req.IdempotencyKey = "task-1"
	resp, err := here.cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Host == nil || resp.Host.ID != link || resp.Host.Name != "Build Server" || resp.Host.ServerID != there.cfgMgr.ServerID() {
		t.Fatalf("placed on %+v, want the build server", resp.Host)
	}
	if ws, ok, _ := there.store.GetWorkspace(resp.Workspace.ID); !ok || ws.ProjectID != there.project.ID || !strings.HasPrefix(ws.Cwd, filepath.Dir(there.repo)) {
		t.Errorf("the build server has workspace %+v", ws)
	}
	if list, _ := here.store.ListWorkspaces(true); len(list) != 0 {
		t.Errorf("this host has %d workspaces too", len(list))
	}
	if !strings.HasPrefix(resp.PlacedBecause, "Build Server at ") || !strings.HasSuffix(resp.PlacedBecause, "(CPU 70%) has no free slot") {
		t.Errorf("placed because %q", resp.PlacedBecause)
	}
	if resp.Session == nil {
		t.Fatal("no session")
	}
	if l := there.hostLoad(ctx); l.Running != 1 || l.Reserved != 0 {
		t.Errorf("the reservation did not turn into the session: %+v", l)
	}

	// The load turned around, but the retry of a request belongs where the first one went.
	here.cpu.Store(0)
	there.cpu.Store(79)
	here.conn.placer.Refresh(ctx)
	again, err := here.cl.CreateWorkspace(ctx, req)
	if err != nil || again.Workspace.ID != resp.Workspace.ID || again.PlacedBecause != resp.PlacedBecause {
		t.Errorf("a retry made %q, %v; want %q", again.Workspace.ID, err, resp.Workspace.ID)
	}
	if list, _ := there.store.ListWorkspaces(true); len(list) != 1 {
		t.Errorf("the build server has %d workspaces", len(list))
	}

	st, err := here.cl.PlacementStatus(ctx)
	if err != nil || len(st.Hosts) != 2 || st.Hosts[0].ID != "" || st.Hosts[1].Load == nil || st.Hosts[1].Load.Running != 1 || !st.Hosts[0].Next || !strings.Contains(st.Why, "; Build Server at ") || st.Last == nil || st.Last.Host != "Build Server" || st.Last.Why != resp.PlacedBecause {
		t.Errorf("status %+v, %v", st, err)
	}
}

func TestPlacementKeepsWorkHereThatOthersCannotDo(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 8)
	here.cpu.Store(70)
	here.conn.placer.Refresh(ctx)
	local := func(name string, req protocol.CreateWorkspaceRequest) {
		t.Helper()
		resp, err := here.cl.CreateWorkspace(ctx, req)
		if err != nil || resp.Host != nil {
			t.Errorf("%s: host %+v, %v; want this host", name, resp.Host, err)
		}
	}
	req := here.request("")
	req.CreateWorktree = false
	local("the checkout itself", req)
	req = here.request("Look")
	req.InitialAttachments = []protocol.SessionAttachment{{Type: "uploaded_file", Path: filepath.Join(here.repo, "a.png")}}
	local("an uploaded file", req)
	gitT(t, here.repo, "commit", "--quiet", "--allow-empty", "-m", "not pushed")
	local("commits that were not pushed", here.request("Hello"))
	if list, _ := there.store.ListWorkspaces(true); len(list) != 0 {
		t.Errorf("the other host got %d workspaces", len(list))
	}

	// A client without the right to manage the daemon must not reach other hosts through it.
	gitT(t, here.repo, "push", "--quiet", "origin", "main")
	resp, err := here.placeKeyed(ctx, nil, here.request("Hello"), "", false)
	if err != nil || resp.Host != nil {
		t.Errorf("a limited client was placed on %+v, %v", resp.Host, err)
	}
	if resp, err = here.placeKeyed(ctx, nil, here.request("Hello"), "", true); err != nil || resp.Host == nil {
		t.Errorf("the pushed branch was not placed on the idle host: %v", err)
	}
}

// forgetProject leaves h without the project and its checkout.
func (h *placedHost) forgetProject(t *testing.T, ctx context.Context) {
	t.Helper()
	if err := h.cl.RemoveProject(ctx, h.project.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(h.repo); err != nil {
		t.Fatal(err)
	}
}

func TestPlacementClonesTheProjectWhereItIsMissing(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, link := newPlacedHosts(t, ctx, 8)
	there.forgetProject(t, ctx)
	here.cpu.Store(70)
	there.cpu.Store(5)
	here.conn.placer.Refresh(ctx)
	projects := func() []protocol.Project {
		t.Helper()
		list, err := there.store.ListProjects()
		if err != nil {
			t.Fatal(err)
		}
		return list
	}

	// A clone would lack the commit, so there is none.
	gitT(t, here.repo, "commit", "--quiet", "--allow-empty", "-m", "not pushed")
	if resp, err := here.cl.CreateWorkspace(ctx, here.request("Hello")); err != nil || resp.Host != nil {
		t.Fatalf("commits that were not pushed: placed on %+v, %v", resp.Host, err)
	}
	if list := projects(); len(list) != 0 {
		t.Fatalf("cloned for work that cannot go there: %+v", list)
	}
	gitT(t, here.repo, "push", "--quiet", "origin", "main")

	// Tasks that start together share one clone.
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			resp, err := here.placeWorkspace(ctx, nil, here.request("Hello"))
			if err != nil || resp.Host == nil || resp.Host.ID != link {
				t.Errorf("placed on %+v, %v; want the build server", resp.Host, err)
			}
		})
	}
	wg.Wait()
	list := projects()
	if len(list) != 1 || !strings.HasPrefix(list[0].Path, there.cfgMgr.HomeDir()) {
		t.Fatalf("projects of the build server: %+v", list)
	}
	if l := there.hostLoad(ctx); l.Reserved != 0 {
		t.Errorf("%d reservations are left", l.Reserved)
	}
}

func TestPlacementSaysWhyAHostCouldNotClone(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 8)
	there.forgetProject(t, ctx)
	there.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Labels = map[string]string{"gpu": "yes"} })
	// The folder for projects is a file, so nothing can be cloned into it.
	if err := os.WriteFile(filepath.Join(there.cfgMgr.HomeDir(), "projects"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	here.conn.placer.Refresh(ctx)
	req := here.request("Hello")
	req.Placement.NodeSelector = map[string]string{"gpu": "yes"}
	start := time.Now()
	_, err := here.cl.CreateWorkspace(ctx, req)
	if err == nil || !strings.Contains(err.Error(), "Build Server: could not clone the project: ") {
		t.Errorf("refused with %v", err)
	}
	if waited := time.Since(start); waited > placementWait/2 {
		t.Errorf("waited %v for a host that cannot clone", waited)
	}
	// Work without the label goes on here.
	there.cpu.Store(5)
	here.cpu.Store(70)
	here.conn.placer.Refresh(ctx)
	resp, err := here.cl.CreateWorkspace(ctx, here.request("Hello"))
	if err != nil || resp.Host != nil {
		t.Errorf("placed on %+v, %v; want this host", resp.Host, err)
	}
	// The less loaded host did not get it, and the user can see why, now and later.
	st, err := here.cl.PlacementStatus(ctx)
	if want := " was passed over: could not clone the project: "; err != nil || !strings.Contains(resp.PlacedBecause, want) || st.Last == nil || st.Last.Why != resp.PlacedBecause || strings.Contains(st.Last.Why, "\n") {
		t.Errorf("placed because %q; the status has %+v, %v", resp.PlacedBecause, st.Last, err)
	}
}

func TestWhyPlaced(t *testing.T) {
	caps := protocol.PlacementConfig{MaxSessions: 8, MaxCPUPercent: 80, MaxMemoryPercent: 85}
	host := func(name string, score, cpu, memory float64, slots, running int) placement.Candidate {
		return placement.Candidate{Host: placement.Host{ID: name, Name: name}, Load: protocol.HostLoad{Cores: 8, Score: score, CPUPercent: &cpu, MemoryPercent: &memory, Slots: &slots, Running: running, Caps: caps}}
	}
	oracle, air, pro := host("oracle", .2, 3, 17, 3, 0), host("macbook-air", .6375, 51, 40, 2, 3), host("macbook-pro", .85, 68, 40, 1, 2)
	pve3 := host("pve3", 2.35, 45, 40, 0, 1)
	load1 := 47.0
	pve3.Load.Cores, pve3.Load.Load1 = 20, &load1
	st := protocol.PlacementStatus{Hosts: []protocol.PlacementHost{{ID: "macbook-pro"}, {ID: "macbook-air"}, {ID: "oracle"}, {ID: "pve3"}, {ID: "nas", Name: "nas", Reason: protocol.PlacementOffline}}}
	ready := []placement.Candidate{oracle, air, pro, pve3}
	const busy = "; macbook-pro at 85% of its limits (CPU 68%) is more loaded; pve3 at 235% of its limits (load average 47 on 20 cores) has no free slot; nas takes no work: offline"
	if got, want := whyPlaced(oracle, ready, st, nil, protocol.HostRules{}), "oracle at 20% of its limits (memory 17%) with 3 free slots; macbook-air at 64% of its limits (CPU 51%) is more loaded"+busy; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	passed := passedOver(st, map[string]string{"oracle": protocol.PlacementNoProject}, map[string]error{"oracle": errors.New("API rate limit\nexceeded")}, protocol.HostRules{})
	if got, want := whyPlaced(air, ready, st, passed, protocol.HostRules{}), "macbook-air at 64% of its limits (CPU 51%) with 2 free slots; oracle at 20% of its limits (memory 17%) was passed over: could not clone the project: API rate limit exceeded"+busy; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got, want := whyNext(protocol.PlacementStatus{Hosts: st.Hosts[4:]}), "no host takes new work (nas: offline)"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestPlacementFillsHostsToTheirCaps(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	was := placementWait
	placementWait = time.Second
	t.Cleanup(func() { placementWait = was })
	here, there, _ := newPlacedHosts(t, ctx, 2)
	var wg sync.WaitGroup
	var failed atomic.Int32
	var reason atomic.Value
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := here.placeWorkspace(ctx, nil, here.request(waitsForever)); err != nil {
				failed.Add(1)
				reason.Store(err.Error())
			}
		}()
	}
	wg.Wait()
	if a, b := here.hostLoad(ctx), there.hostLoad(ctx); a.Running != 2 || b.Running != 2 || a.Reserved+b.Reserved != 0 || failed.Load() != 2 {
		t.Errorf("running %d and %d, reserved %d and %d, refused %d; want 2 and 2 and 2 refused (%v)", a.Running, b.Running, a.Reserved, b.Reserved, failed.Load(), reason.Load())
	}
	msg, _ := reason.Load().(string)
	if !strings.Contains(msg, "Build Server: runs 2 sessions, its cap") {
		t.Errorf("the refusal does not say why: %q", msg)
	}
	// The caps are for automatic placement. Who chooses a host gets it.
	req := here.request("Hello")
	req.Placement = nil
	if _, err := here.cl.CreateWorkspace(ctx, req); err != nil {
		t.Errorf("a chosen host refused: %v", err)
	}
}

func TestConfigFromAnOlderClientKeepsTheCaps(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Placement = protocol.PlacementConfig{MaxSessions: 3, MaxCPUPercent: 50}
	cfg.BackupModels = []protocol.BackupModel{{Provider: "demo", Model: "kaji-careful"}}
	cfg.QuickReplies = []string{"Run the tests"}
	cfg.Worktrees.Root = t.TempDir()
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cfg)
	var old map[string]any
	_ = json.Unmarshal(raw, &old)
	delete(old, "placement")
	delete(old, "turnRepeatCalls")
	delete(old, "turnRetries")
	delete(old, "backupModels")
	delete(old, "quickReplies")
	delete(old, "worktrees")
	if err := cl.Call(ctx, protocol.MsgDaemonConfigSetReq, old, nil); err != nil {
		t.Fatal(err)
	}
	if got := d.cfgMgr.Config().Placement; got.MaxSessions != 3 || got.MaxCPUPercent != 50 {
		t.Errorf("the caps are now %+v", got)
	}
	if got := d.cfgMgr.Config().TurnRepeatCalls; got != protocol.DefaultTurnRepeatCalls {
		t.Errorf("turn_repeat_calls is now %d", got)
	}
	if got := d.cfgMgr.Config().TurnRetries; got != protocol.DefaultTurnRetries {
		t.Errorf("turn_retries is now %d", got)
	}
	if got := d.cfgMgr.Config().BackupModels; len(got) != 1 {
		t.Errorf("backup_models are now %+v", got)
	}
	if got := d.cfgMgr.Config().QuickReplies; len(got) != 1 {
		t.Errorf("quick_replies are now %q", got)
	}
	if got := d.cfgMgr.Config().Worktrees; got != cfg.Worktrees {
		t.Errorf("worktrees are now %+v", got)
	}
	cfg.BackupModels = append(cfg.BackupModels, cfg.BackupModels[0])
	if _, err := cl.SetDaemonConfig(ctx, cfg); err == nil {
		t.Error("a list with the same model twice was accepted")
	}
	cfg.BackupModels, cfg.QuickReplies, cfg.Worktrees.Root = nil, nil, ""
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil || d.cfgMgr.Config().Worktrees.Root != "" {
		t.Errorf("the folder for worktrees was not cleared: %+v, %v", d.cfgMgr.Config().Worktrees, err)
	}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil || len(d.cfgMgr.Config().BackupModels) != 0 {
		t.Errorf("the list was not cleared: %+v, %v", d.cfgMgr.Config().BackupModels, err)
	}
	if got := d.cfgMgr.Config().QuickReplies; len(got) != 0 {
		t.Errorf("the quick replies were not cleared: %q", got)
	}
}

// setPlacement changes the placement config of h as a client does.
func (h *placedHost) setPlacement(t *testing.T, ctx context.Context, edit func(*protocol.PlacementConfig)) {
	t.Helper()
	cfg, err := h.cl.GetDaemonConfig(ctx)
	if err == nil {
		edit(&cfg.Placement)
		_, err = h.cl.SetDaemonConfig(ctx, cfg)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestPlacementFollowsLabelsAndTaints(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, link := newPlacedHosts(t, ctx, 8)
	// This host is always the less loaded one.
	there.cpu.Store(40)
	here.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Taints = []string{"team=web"} })
	there.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Labels = map[string]string{"gpu": "yes"} })
	here.conn.placer.Refresh(ctx)
	request := func(rules protocol.HostRules) protocol.CreateWorkspaceRequest {
		req := here.request("Hello")
		req.Placement.HostRules = rules
		return req
	}
	gpu := map[string]string{"gpu": "yes"}
	for _, tc := range []struct {
		name  string
		rules protocol.HostRules
		there bool
	}{
		{"a taint keeps other work off this host", protocol.HostRules{}, true},
		{"a tolerated taint does not", protocol.HostRules{Tolerations: []string{"team"}}, false},
		{"a label only the other host has", protocol.HostRules{NodeSelector: gpu, Tolerations: []string{"*"}}, true},
	} {
		resp, err := here.cl.CreateWorkspace(ctx, request(tc.rules))
		if err != nil || (resp.Host != nil && resp.Host.ID == link) != tc.there {
			t.Errorf("%s: placed on %+v, %v", tc.name, resp.Host, err)
		}
	}
	st, err := here.cl.PlacementStatus(ctx)
	if err != nil || st.Hosts[0].Reason != protocol.PlacementTaint || st.Hosts[0].Next || !st.Hosts[1].Next || st.Hosts[1].Load.Caps.Labels["gpu"] != "yes" {
		t.Errorf("status %+v, %v", st, err)
	}

	for _, tc := range []struct {
		name string
		req  protocol.CreateWorkspaceRequest
		want []string
	}{
		{"nobody has the label", request(protocol.HostRules{NodeSelector: map[string]string{"gpu": "no"}, Tolerations: []string{"*"}}), []string{"no host matches", "Build Server: lacks the label gpu=no"}},
		{"only this host may do it", func() protocol.CreateWorkspaceRequest {
			req := request(protocol.HostRules{})
			req.CreateWorktree = false
			return req
		}(), []string{"no host matches", "has the taint team=web, which the work does not tolerate"}},
		{"a selector that is none", request(protocol.HostRules{NodeSelector: map[string]string{"a b": "c"}}), []string{"nodeSelector"}},
	} {
		start := time.Now()
		_, err := here.cl.CreateWorkspace(ctx, tc.req)
		for _, want := range tc.want {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v, want %q", tc.name, err, want)
			}
		}
		if waited := time.Since(start); waited > placementWait/2 {
			t.Errorf("%s: waited %v for a host that cannot come", tc.name, waited)
		}
	}

	// The host checks again, as the reading the leading daemon chose it by may be old.
	there.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Labels, c.Taints = nil, []string{"ci"} })
	res, err := there.reserve(ctx, protocol.HostReserveRequest{HostRules: protocol.HostRules{NodeSelector: gpu}})
	if err != nil || res.ID != "" || res.Reason != protocol.PlacementLabels {
		t.Errorf("reserved %+v, %v", res, err)
	}
	if res, err = there.reserve(ctx, protocol.HostReserveRequest{}); err != nil || res.Reason != protocol.PlacementTaint {
		t.Errorf("reserved %+v, %v on a tainted host", res, err)
	}
	if err := there.cl.Call(ctx, protocol.MsgHostReserveReq, protocol.HostReserveRequest{RemoteURL: "x", HostRules: protocol.HostRules{Tolerations: []string{"=x"}}}, nil); err == nil || !strings.Contains(err.Error(), "tolerations") {
		t.Errorf("a toleration without a key: %v", err)
	}

	// Taints are for automatic placement. Who chooses a host gets it.
	req := here.request("Hello")
	req.Placement = nil
	if resp, err := here.cl.CreateWorkspace(ctx, req); err != nil || resp.Host != nil {
		t.Errorf("a chosen host refused: %v", err)
	}
}

func TestPlacementWaitsForAFullHostThatMatches(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	was, wasBusy := placementWait, placementBusyWait
	placementWait, placementBusyWait = time.Second, 3*time.Second
	t.Cleanup(func() { placementWait, placementBusyWait = was, wasBusy })
	here, there, _ := newPlacedHosts(t, ctx, 8)
	there.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Labels = map[string]string{"gpu": "yes"} })
	there.cpu.Store(100)
	here.conn.placer.Refresh(ctx)
	req := here.request("Hello")
	req.Placement.NodeSelector = map[string]string{"gpu": "yes"}
	start := time.Now()
	_, err := here.placeWorkspace(ctx, nil, req)
	if err == nil || !strings.Contains(err.Error(), "no host has room") || !strings.Contains(err.Error(), "Build Server: CPU is 100% used") || !strings.Contains(err.Error(), "lacks the label gpu=yes") {
		t.Errorf("refused with %v", err)
	}
	if waited := time.Since(start); waited < placementBusyWait {
		t.Errorf("gave up after %v", waited)
	}
}

func TestPlacementQueuesUntilTheCPUIsFree(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	was := placementWait
	placementWait = 100 * time.Millisecond
	t.Cleanup(func() { placementWait = was })
	here, there, _ := newPlacedHosts(t, ctx, 8)
	for _, h := range []*placedHost{here, there} {
		h.cpu.Store(82)
	}
	here.conn.placer.Refresh(ctx)
	for _, h := range []*placedHost{here, there} {
		if l := h.hostLoad(ctx); l.Reason != protocol.PlacementCPU {
			t.Fatalf("a busy host accepts work: %+v", l)
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := here.placeWorkspace(ctx, nil, here.request("Hello"))
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("not queued: %v", err)
	case <-time.After(10 * placementWait):
	}
	here.cpu.Store(1)
	there.cpu.Store(1)
	if err := <-done; err != nil {
		t.Errorf("queued work was not placed once the CPU was free: %v", err)
	}
}

func TestLoadAverageDoesNotCloseAnIdleHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	busy, load1 := 3.0, 40.0
	var known atomic.Bool
	known.Store(true)
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: func() protocol.MachineStatus {
		st := protocol.MachineStatus{Cores: 8, Load1: &load1}
		if known.Load() {
			st.CPUBusyPercent = &busy
		}
		return st
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if l := d.hostLoad(ctx); !l.Accepting || l.CPUPercent == nil || *l.CPUPercent != busy {
		t.Errorf("an idle host with a high load average: %+v", l)
	}
	known.Store(false)
	if r := d.loadReading(ctx); r.CPUPercent == nil || *r.CPUPercent != 500 {
		t.Errorf("without a CPU reading the load average does not count: %+v", r)
	}
}

func TestPlacementKeyBelongsToItsRules(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 8)
	there.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Labels = map[string]string{"gpu": "yes"} })
	here.conn.placer.Refresh(ctx)
	req := here.request("Hello")
	req.IdempotencyKey = "task-1"
	req.Placement.NodeSelector = map[string]string{"gpu": "yes"}
	first, err := here.cl.CreateWorkspace(ctx, req)
	if err != nil || first.Host == nil {
		t.Fatalf("placed on %+v, %v", first.Host, err)
	}
	// The retry finds its workspace even when the host would not match any more.
	there.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Labels, c.Taints = nil, []string{"ci"} })
	here.conn.placer.Refresh(ctx)
	if again, err := here.cl.CreateWorkspace(ctx, req); err != nil || again.Workspace.ID != first.Workspace.ID {
		t.Errorf("a retry made %q, %v; want %q", again.Workspace.ID, err, first.Workspace.ID)
	}
	req.Placement.NodeSelector = map[string]string{"gpu": "no"}
	if _, err := here.cl.CreateWorkspace(ctx, req); err == nil || !strings.Contains(err.Error(), "key_conflict") {
		t.Errorf("the key was taken for other rules: %v", err)
	}
}

func TestConfigKeepsAndClearsLabelsAndTaints(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Placement = protocol.PlacementConfig{Disabled: true, MaxSessions: 3, Labels: map[string]string{"gpu": "yes", "zone": "home"}, Taints: []string{"ci", "slow"}}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	live := d.cfgMgr.Config().Placement

	// A client that predates labels and taints sends the caps without them, and leaves out the caps at their default.
	raw, _ := json.Marshal(cfg)
	var old map[string]any
	_ = json.Unmarshal(raw, &old)
	old["placement"] = map[string]any{"maxCpuPercent": 50}
	if err := cl.Call(ctx, protocol.MsgDaemonConfigSetReq, old, nil); err != nil {
		t.Fatal(err)
	}
	got := d.cfgMgr.Config().Placement
	if protocol.FormatHostLabels(got.Labels) != "gpu=yes,zone=home" || len(got.Taints) != 2 || got.MaxCPUPercent != 50 {
		t.Errorf("after an older client: %+v", got)
	}
	if got.Disabled || got.MaxSessions != 0 {
		t.Errorf("caps cannot be put back to their default: %+v", got)
	}

	cfg.Placement.Labels, cfg.Placement.Taints = map[string]string{"zone": "work"}, []string{"night"}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got := d.cfgMgr.Config().Placement; protocol.FormatHostLabels(got.Labels) != "zone=work" || len(got.Taints) != 1 {
		t.Errorf("new labels and taints were mixed with the old ones: %+v", got)
	}
	if protocol.FormatHostLabels(live.Labels) != "gpu=yes,zone=home" || live.Taints[0] != "ci" {
		t.Errorf("a config someone had read changed to %+v", live)
	}

	for _, bad := range []protocol.PlacementConfig{{Labels: map[string]string{"a b": "c"}}, {Taints: []string{"a=b=c"}}} {
		cfg.Placement = bad
		if _, err := cl.SetDaemonConfig(ctx, cfg); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	cfg.Placement = protocol.PlacementConfig{}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got := d.cfgMgr.Config().Placement; len(got.Labels)+len(got.Taints) != 0 {
		t.Errorf("not cleared: %+v", got)
	}
}

// TestPlacementListsADaemonOnce: a daemon that is saved under two addresses counts once, by the one that is connected.
func TestPlacementListsADaemonOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, link := newPlacedHosts(t, ctx, 4)
	if _, err := here.store.SaveConnectedHost(protocol.ConnectedHost{ID: "a-second-address", Name: "Old address", URL: "ws://127.0.0.1:1/ws", ServerID: there.cfgMgr.ServerID(), Status: "offline"}); err != nil {
		t.Fatal(err)
	}
	hosts := placementSource{here.Daemon}.Hosts()
	if len(hosts) != 2 || hosts[0].ID != "" || hosts[1].ID != link || !hosts[1].Online {
		t.Fatalf("hosts = %+v", hosts)
	}
}
