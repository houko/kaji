//go:build !js

package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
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
	if err != nil || again.Workspace.ID != resp.Workspace.ID {
		t.Errorf("a retry made %q, %v; want %q", again.Workspace.ID, err, resp.Workspace.ID)
	}
	if list, _ := there.store.ListWorkspaces(true); len(list) != 1 {
		t.Errorf("the build server has %d workspaces", len(list))
	}

	st, err := here.cl.PlacementStatus(ctx)
	if err != nil || len(st.Hosts) != 2 || st.Hosts[0].ID != "" || st.Hosts[1].Load == nil || st.Hosts[1].Load.Running != 1 {
		t.Errorf("status %+v, %v", st, err)
	}
}

func TestPlacementKeepsWorkHereThatOthersCannotDo(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 8)
	here.cpu.Store(75)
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
	cfg.BackupModels = append(cfg.BackupModels, cfg.BackupModels[0])
	if _, err := cl.SetDaemonConfig(ctx, cfg); err == nil {
		t.Error("a list with the same model twice was accepted")
	}
	cfg.BackupModels = nil
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil || len(d.cfgMgr.Config().BackupModels) != 0 {
		t.Errorf("the list was not cleared: %+v, %v", d.cfgMgr.Config().BackupModels, err)
	}
}
