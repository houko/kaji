//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/cloud"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// fakeCloudProvider has room for one machine, which is a second daemon of the test.
type fakeCloudProvider struct {
	mu      sync.Mutex
	running bool
}

func (p *fakeCloudProvider) Offer(_ context.Context, s protocol.CloudNodeSpec) (cloud.Offer, error) {
	return cloud.Offer{Spec: s, Arch: "amd64", Image: "ubuntu", Price: protocol.CloudPrice{Known: true, Hourly: 0.1, Currency: "USD"}}, nil
}

func (p *fakeCloudProvider) Create(context.Context, cloud.Request) error { return p.set(true) }

func (p *fakeCloudProvider) Destroy(context.Context, cloud.Request) error { return p.set(false) }

func (p *fakeCloudProvider) set(running bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running = running
	return nil
}

func (p *fakeCloudProvider) Find(context.Context, cloud.Request) (*cloud.Machine, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return nil, nil
	}
	return &cloud.Machine{Address: "203.0.113.7"}, nil
}

// TestCloudNodeJoinsPlacement approves a node, places work on it and destroys it, with a second daemon in place of the machine.
func TestCloudNodeJoinsPlacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, build := newPlacedHosts(t, ctx, 4)
	if err := here.cl.RemoveHubHost(ctx, build); err != nil {
		t.Fatal(err)
	}
	// Before the daemon reads its load for the first time, since it smooths the readings.
	here.cpu.Store(75)
	provider := &fakeCloudProvider{}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("cloud_pool: {providers: []}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", MachineLoad: here.load, Cloud: &CloudOptions{
		Open:        func(string, map[string]string) (cloud.Provider, error) { return provider, nil },
		Installable: func(string) error { return nil },
		Install:     func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run:         func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
		HostURL:     func(string) string { return there.WSURL() },
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	owner := &placedHost{Daemon: d, repo: here.repo}
	changed := make(chan struct{}, 100)
	owner.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
		if sm.Type == protocol.MsgCloudNodesChanged {
			select {
			case changed <- struct{}{}:
			default:
			}
		}
	}})
	if owner.project, err = owner.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: here.repo}); err != nil {
		t.Fatal(err)
	}

	quote := protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws", Name: "builder"}}
	if _, err := owner.cl.CloudQuote(ctx, quote); err == nil {
		t.Fatal("a quote without credentials")
	}
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": "AKIA", "secretAccessKey": "s3cret"}}); err != nil {
		t.Fatal(err)
	}
	q, err := owner.cl.CloudQuote(ctx, quote)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: 0.05, Currency: "USD"}); err == nil || provider.running {
		t.Fatalf("another price was approved: %v", err)
	}
	node, err := owner.cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the node to be ready", func() bool {
		st, err := owner.cl.CloudStatus(ctx)
		return err == nil && len(st.Nodes) == 1 && st.Nodes[0].Phase == protocol.CloudNodeReady
	})
	select {
	case <-changed:
	default:
		t.Error("clients were not told about the node")
	}

	d.conn.placer.Refresh(ctx)
	resp, err := owner.cl.CreateWorkspace(ctx, owner.request(waitsForever))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Host == nil || resp.Host.ID != node.HostID || resp.Host.Name != "builder" {
		t.Fatalf("placed on %+v, want the cloud node", resp.Host)
	}

	if err := owner.cl.RemoveHubHost(ctx, node.HostID); err == nil || !strings.Contains(err.Error(), "kaji cloud destroy") {
		t.Fatalf("the host of a machine that costs money was removed: %v", err)
	}
	if err := owner.cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: "builder"}); err == nil || !strings.Contains(err.Error(), "working") {
		t.Fatalf("a working node was destroyed: %v", err)
	}
	if err := owner.cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: "builder", Force: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the node to be gone", func() bool {
		st, err := owner.cl.CloudStatus(ctx)
		return err == nil && len(st.Nodes) == 0
	})
	hosts, err := owner.cl.ListHubHosts(ctx)
	if err != nil || len(hosts) != 0 || provider.running {
		t.Fatalf("hosts = %+v %v, machine running = %v", hosts, err, provider.running)
	}
}

// TestCloudActivity asks a daemon what a node's owner asks before it destroys the node.
func TestCloudActivity(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	_, there, _ := newPlacedHosts(t, ctx, 4)
	activity := func() protocol.CloudActivity {
		t.Helper()
		var a protocol.CloudActivity
		if err := there.cl.Call(ctx, protocol.MsgCloudActivityReq, nil, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	unsaved := func(want string) {
		t.Helper()
		a := activity()
		if got := strings.Join(a.Unsaved, "\n"); len(a.Working) != 0 || (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Fatalf("activity = %+v, want %q unsaved", a, want)
		}
	}
	gitT(t, there.repo, "pull", "--quiet", "origin", "main")
	unsaved("")

	// An agent made this worktree itself; the daemon has no workspace for it.
	tree := filepath.Join(filepath.Dir(there.repo), "side")
	gitT(t, there.repo, "worktree", "add", "--quiet", "-b", "side", tree)
	unsaved("")
	if err := os.WriteFile(filepath.Join(tree, "new.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Git names the directory without the links on the way to it, such as macOS's /var.
	resolved, err := filepath.EvalSymlinks(tree)
	if err != nil {
		t.Fatal(err)
	}
	unsaved("uncommitted changes in " + resolved)
	gitT(t, tree, "add", ".")
	gitT(t, tree, "commit", "--quiet", "-m", "new")
	unsaved("commits on no remote")
	gitT(t, tree, "push", "--quiet", "origin", "side")
	unsaved("")

	plain := filepath.Join(filepath.Dir(there.repo), "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := there.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: plain}); err != nil {
		t.Fatal(err)
	}
	unsaved("")
	if err := os.WriteFile(filepath.Join(plain, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	unsaved("not a Git repository")

	req := there.request(waitsForever)
	req.Placement = nil
	if _, err := there.cl.CreateWorkspace(ctx, req); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "the turn to count as work", func() bool { return len(activity().Working) > 0 })
}

// TestCloudActivityOfTheHomeFolder: a session that ran in the home folder must not keep a paid machine alive for the files of its tools, but a repository there may.
func TestCloudActivityOfTheHomeFolder(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	home := t.TempDir()
	t.Setenv("HOME", home)
	d, err := Start(Options{HomeDir: filepath.Join(home, ".kaji"), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	write := func(rel string) {
		t.Helper()
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	unsaved := func() string {
		t.Helper()
		work, err := d.unsavedWork(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(work, "\n")
	}
	for _, rel := range []string{".claude/projects/a.jsonl", ".config/everyapi/credentials.json", ".cache/go/x", ".bashrc", "notes.txt"} {
		write(rel)
	}
	for _, dir := range []string{home, filepath.Join(home, ".claude", "projects")} {
		if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir}); err != nil {
			t.Fatal(err)
		}
	}
	if got := unsaved(); got != "" {
		t.Fatalf("the home folder counts as work: %s", got)
	}
	// Tools check out repositories of their own, such as plugins.
	gitT(t, home, "init", "--quiet", filepath.Join(home, ".cache", "plugin"))
	write(".cache/plugin/new.txt")
	repo := filepath.Join(home, "src", "shop")
	gitT(t, home, "init", "--quiet", "-b", "main", repo)
	if got := unsaved(); got != "" {
		t.Fatalf("an empty repository counts as work: %s", got)
	}
	write("src/shop/main.go")
	if got := unsaved(); !strings.Contains(got, "uncommitted changes in ") || strings.Contains(got, "plugin") {
		t.Errorf("unsaved = %q, want only the changes of the repository", got)
	}
}

// TestCloudRequestsThatChangeNeedManage: tokens with less than the right to manage the daemon can read about nodes at most.
func TestCloudRequestsThatChangeNeedManage(t *testing.T) {
	for _, msg := range []string{protocol.MsgCloudLoginReq, protocol.MsgCloudLogoutReq, protocol.MsgCloudQuoteReq, protocol.MsgCloudApproveReq, protocol.MsgCloudDestroyReq} {
		if got := inboundPermissions[msg]; len(got) != 1 || got[0] != protocol.PermDaemonManage {
			t.Errorf("%s needs %v", msg, got)
		}
	}
}

// TestPoolMakesANodeForWaitingWork: no host has room, so the approved pool creates a node, and the work starts there without anybody doing more.
func TestPoolMakesANodeForWaitingWork(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	grow := placementGrowAfter
	placementGrowAfter = 100 * time.Millisecond
	t.Cleanup(func() { placementGrowAfter = grow })
	here, there, _ := newPlacedHosts(t, ctx, 4)
	here.cpu.Store(100)
	provider := &fakeCloudProvider{}
	home := t.TempDir()
	// The second daemon stands for the machine and has no EveryAPI.
	config := "cloud_pool:\n  enabled: true\n  types: {t3.large: 0.1}\n  providers: []\n  github: \"off\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", MachineLoad: here.load, Cloud: &CloudOptions{
		Open:        func(string, map[string]string) (cloud.Provider, error) { return provider, nil },
		Installable: func(string) error { return nil },
		Install:     func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run:         func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
		HostURL:     func(string) string { return there.WSURL() },
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	var mu sync.Mutex
	var said []string
	owner := &placedHost{Daemon: d, repo: here.repo}
	owner.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{OnPlacementUpdate: func(u protocol.PlacementUpdate) {
		mu.Lock()
		defer mu.Unlock()
		said = append(said, u.Message)
	}})
	if owner.project, err = owner.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: here.repo}); err != nil {
		t.Fatal(err)
	}
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": "AKIA", "secretAccessKey": "s3cret"}}); err != nil {
		t.Fatal(err)
	}
	req := owner.request(waitsForever)
	req.IdempotencyKey, req.Subscribe = "task-1", true
	resp, err := owner.cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	st, err := owner.cl.CloudStatus(ctx)
	if err != nil || len(st.Nodes) != 1 || !st.Nodes[0].Pool || resp.Host == nil || resp.Host.ID != st.Nodes[0].HostID {
		t.Fatalf("placed on %+v, nodes = %+v, %v", resp.Host, st.Nodes, err)
	}
	if !st.Pool.Enabled || st.Providers[0].Budget == nil || st.Providers[0].Budget.HourlyUSD <= 0.1 || len(st.Pool.Settings) == 0 {
		t.Fatalf("pool = %+v", st.Pool)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(strings.Join(said, "\n"), "Queued until a new cloud node is ready") {
		t.Errorf("said %q", said)
	}
	if err := owner.cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: st.Nodes[0].ID, Force: true}); err != nil {
		t.Fatal(err)
	}
}

// TestCloudLayersComeFromTheProject reads the toolchains from the project of a repository on this computer.
func TestCloudLayersComeFromTheProject(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, _, _ := newPlacedHosts(t, ctx, 4)
	if err := os.WriteFile(filepath.Join(here.repo, "go.mod"), []byte("module shop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	remote := here.git.RemoteURL(ctx, here.repo)
	if layers, from := here.cloudLayers(ctx, remote); strings.Join(layers, ",") != "go" || from != "found go.mod" {
		t.Fatalf("layers = %v from %q", layers, from)
	}
	if layers, from := here.cloudLayers(ctx, "acme/other"); len(layers) != 0 || !strings.Contains(from, "--layers") {
		t.Fatalf("layers of an unknown repository = %v from %q", layers, from)
	}
}
