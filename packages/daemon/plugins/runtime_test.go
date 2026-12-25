//go:build !js

package plugins

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestMain lets the test binary double as a plugin server process: with KAJI_FAKE_PLUGIN=1 it speaks the plugin process protocol on stdio.
func TestMain(m *testing.M) {
	if os.Getenv("KAJI_FAKE_PLUGIN") == "1" {
		runFakePlugin()
		return
	}
	os.Exit(m.Run())
}

func runFakePlugin() {
	out := json.NewEncoder(os.Stdout)
	var mu sync.Mutex
	send := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		_ = out.Encode(v)
	}
	fmt.Fprintln(os.Stderr, "fake plugin booted")
	fmt.Println("plain stdout line")
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var msg map[string]any
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		reqID, _ := msg["requestId"].(string)
		switch msg["type"] {
		case "initialize":
			send(map[string]any{
				"type":            "ready",
				"methods":         []string{"echo", "notify"},
				"subscriptions":   []string{"ticks"},
				"hooks":           []string{HookSessionOpenBefore, HookCommandRunBefore},
				"tools":           []map[string]any{{"name": "add", "description": "Add two numbers", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "number"}, "b": map[string]any{"type": "number"}}}}},
				"usageSources":    []map[string]any{{"id": "fake-usage", "label": "Fake Usage"}},
				"tunnelProviders": []map[string]any{{"id": "fake-tunnel", "label": "Fake Tunnel"}},
				"providers":       []map[string]any{{"id": "fake-acp", "label": "Fake ACP", "command": []string{"/bin/sh", "-c", "true"}}},
			})
		case "invoke":
			switch msg["method"] {
			case "echo":
				send(map[string]any{"type": "result", "requestId": reqID, "output": map[string]any{"echo": msg["input"]}})
			case "rehook":
				send(map[string]any{"type": "hooks.changed", "hooks": []string{HookSessionOpenBefore, HookCommandRunBefore, HookTerminalCreateBefore}})
				send(map[string]any{"type": "tunnel_providers.changed", "tunnelProviders": []map[string]any{}})
				send(map[string]any{"type": "worktree_manager.changed", "worktreeManager": map[string]any{"hasRemove": true, "hasRestore": false}})
				send(map[string]any{"type": "result", "requestId": reqID, "output": true})
			case "notify":
				for i := 0; i < 2; i++ {
					send(map[string]any{"type": "notification.send", "requestId": fmt.Sprintf("n%d", i), "notification": map[string]any{"title": "Build finished", "body": "ok", "key": "build-1"}})
				}
				send(map[string]any{"type": "timeline.append", "requestId": "t1", "item": map[string]any{"sessionId": "se-1", "title": "Deploy", "text": "Deployed preview"}})
				send(map[string]any{"type": "result", "requestId": reqID, "output": true})
			case "label":
				send(map[string]any{"type": "workspace.labels.set", "requestId": "l1", "labels": map[string]any{"workspaceId": "ws-1", "add": []string{"Deploy"}, "remove": []string{"wip"}}})
				send(map[string]any{"type": "result", "requestId": reqID, "output": true})
			default:
				send(map[string]any{"type": "error", "requestId": reqID, "error": "unknown method"})
			}
		case "subscribe":
			subID, _ := msg["subscriptionId"].(string)
			send(map[string]any{"type": "result", "requestId": reqID, "output": nil})
			for i := 1; i <= 2; i++ {
				send(map[string]any{"type": "subscription.event", "subscriptionId": subID, "event": map[string]any{"tick": i}})
			}
			send(map[string]any{"type": "subscription.closed", "subscriptionId": subID})
		case "hook":
			input, _ := msg["input"].(map[string]any)
			req, _ := input["request"].(map[string]any)
			switch msg["name"] {
			case HookSessionOpenBefore:
				req["env"] = map[string]any{"PLUGIN_ENV": "on"}
				req["wrap"] = []string{"/usr/bin/env"}
				req["tools"] = []string{"add"}
				req["appendSystemPrompt"] = []string{"Follow the team guide."}
			case HookCommandRunBefore:
				env, _ := req["env"].(map[string]any)
				if env == nil {
					env = map[string]any{}
				}
				env["HOOKED"] = "yes-" + fmt.Sprint(req["purpose"])
				req["env"] = env
			}
			send(map[string]any{"type": "result", "requestId": reqID, "output": req})
		case "tool.call":
			in, _ := msg["input"].(map[string]any)
			a, _ := in["a"].(float64)
			b, _ := in["b"].(float64)
			session, _ := msg["session"].(map[string]any)
			send(map[string]any{"type": "result", "requestId": reqID, "output": map[string]any{"text": fmt.Sprintf("%v (session %v)", a+b, session["id"])}})
		case "usage.fetch":
			send(map[string]any{"type": "result", "requestId": reqID, "output": map[string]any{"status": "ok", "usedPercent": 42}})
		case "tunnel.open":
			send(map[string]any{"type": "tunnel.event", "exposureId": msg["exposureId"], "event": map[string]any{"type": "ready", "url": "https://demo.example.test"}})
		case "shutdown":
			return
		}
	}
}

type recordingHost struct {
	mu            sync.Mutex
	notifications []protocol.PluginNotification
	events        []protocol.PluginRPCEventPayload
	closed        []protocol.PluginRPCClosedPayload
	timeline      []protocol.SessionTimelineAppendRequest
	labels        []protocol.WorkspaceLabelsEditRequest
	changes       int
}

func (h *recordingHost) PluginNotification(n protocol.PluginNotification) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.notifications = append(h.notifications, n)
}
func (h *recordingHost) PluginRPCEvent(owner string, ev protocol.PluginRPCEventPayload) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if owner == "client-1" {
		h.events = append(h.events, ev)
	}
}
func (h *recordingHost) PluginRPCClosed(owner string, ev protocol.PluginRPCClosedPayload) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = append(h.closed, ev)
}
func (h *recordingHost) PluginTimelineAppend(req protocol.SessionTimelineAppendRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.timeline = append(h.timeline, req)
	return nil
}
func (h *recordingHost) PluginSetWorkspaceLabels(req protocol.WorkspaceLabelsEditRequest) (protocol.WorkspaceLabelsEditResponse, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.labels = append(h.labels, req)
	return protocol.WorkspaceLabelsEditResponse{Workspace: protocol.Workspace{ID: req.WorkspaceID}, Labels: req.Add}, nil
}
func (h *recordingHost) PluginContributionsChanged() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.changes++
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func newTestManager(t *testing.T) (*Manager, *recordingHost) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mgr := NewManager(st)
	host := &recordingHost{}
	mgr.Configure(t.TempDir(), host)
	t.Cleanup(mgr.Close)
	return mgr, host
}

func writeFakePluginDir(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	manifest := fmt.Sprintf(`id: fake-runtime
name: Fake Runtime
version: 1.0.0
server:
  command: [%q, "-test.run=^$"]
  env:
    KAJI_FAKE_PLUGIN: "1"
settings:
  - key: token
    label: Token
    type: secret
`, exe)
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPluginProcessRuntime(t *testing.T) {
	mgr, host := newTestManager(t)
	dir := writeFakePluginDir(t)

	// The global switch gates installed plugins: installing while it is off starts nothing.
	p, err := mgr.InstallFromDirectory(dir)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if p.Status != protocol.PluginStatusDisabled || mgr.process(p.ID) != nil {
		t.Fatalf("expected disabled plugin while pluginsEnabled is off, got status %q", p.Status)
	}
	mgr.SetGlobalEnabled(true)
	waitFor(t, "plugin running", func() bool { s, _ := mgr.status(p); return s == protocol.PluginStatusRunning })
	if len(p.Settings) != 1 || p.Settings[0].Type != "secret" {
		t.Fatalf("settings schema not loaded: %+v", p.Settings)
	}

	ctx := context.Background()
	res, err := mgr.InvokeContext(ctx, p.ID, "echo", map[string]any{"hello": "world"})
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if echo, _ := res["echo"].(map[string]any); echo["hello"] != "world" {
		t.Fatalf("unexpected invoke result: %+v", res)
	}
	if _, err := mgr.InvokeContext(ctx, p.ID, "missing", nil); err == nil || !strings.Contains(err.Error(), "unknown method") {
		t.Fatalf("expected plugin error, got %v", err)
	}

	// Notifications are deduplicated by key; timeline cards go through the host.
	if _, err := mgr.InvokeContext(ctx, p.ID, "notify", nil); err != nil {
		t.Fatalf("notify: %v", err)
	}
	waitFor(t, "notification and timeline", func() bool {
		host.mu.Lock()
		defer host.mu.Unlock()
		return len(host.notifications) == 1 && len(host.timeline) == 1
	})
	// A plugin labels workspaces through the host, the daemon path sessions and the CLI use.
	if _, err := mgr.InvokeContext(ctx, p.ID, "label", nil); err != nil {
		t.Fatalf("label: %v", err)
	}
	waitFor(t, "workspace labels", func() bool {
		host.mu.Lock()
		defer host.mu.Unlock()
		return len(host.labels) == 1
	})
	host.mu.Lock()
	if l := host.labels[0]; l.WorkspaceID != "ws-1" || len(l.Add) != 1 || l.Add[0] != "Deploy" || len(l.Remove) != 1 || l.Remove[0] != "wip" {
		t.Fatalf("plugin label request: %+v", l)
	}
	if host.notifications[0].PluginID != p.ID || host.notifications[0].Title != "Build finished" || host.timeline[0].PluginID != p.ID {
		t.Fatalf("unexpected notification/timeline: %+v %+v", host.notifications, host.timeline)
	}
	host.mu.Unlock()

	// Subscriptions route events only to their owner and report closure.
	subID, err := mgr.Subscribe(ctx, "client-1", p.ID, "ticks", nil)
	if err != nil || subID == "" {
		t.Fatalf("subscribe: %v", err)
	}
	waitFor(t, "subscription events", func() bool {
		host.mu.Lock()
		defer host.mu.Unlock()
		return len(host.events) == 2 && len(host.closed) == 1
	})

	// Usage sources and tunnel providers.
	snaps := mgr.UsageSnapshots(ctx)
	if len(snaps) != 1 || snaps[0].Provider != "fake-usage" || snaps[0].UsedPercent != 42 || snaps[0].Label != "Fake Usage" {
		t.Fatalf("unexpected usage snapshots: %+v", snaps)
	}
	tps := mgr.TunnelProviders()
	if len(tps) != 1 {
		t.Fatalf("expected one tunnel provider, got %d", len(tps))
	}
	url, err := tps[0].Open(ctx, "http://127.0.0.1:3000")
	if err != nil || url != "https://demo.example.test" {
		t.Fatalf("tunnel open: %q %v", url, err)
	}
	_ = tps[0].Close()

	// command.run.before env reaches the setup command.
	outFile := filepath.Join(t.TempDir(), "out.txt")
	if err := mgr.RunLifecycleCommand(ctx, CommandRunRequest{Cwd: t.TempDir(), Purpose: "setup", Command: "printf %s \"$HOOKED\" > " + outFile}, nil, nil); err != nil {
		t.Fatalf("run lifecycle command: %v", err)
	}
	if b, _ := os.ReadFile(outFile); string(b) != "yes-setup" {
		t.Fatalf("command.run.before env not applied: %q", b)
	}

	// session.open.before: env, wrap, system prompt, and plugin tools served over MCP.
	srv := httptest.NewServer(mgr.ToolsHandler())
	defer srv.Close()
	mgr.SetToolsBaseURL(srv.URL)
	launch, err := mgr.SessionOpenBefore(ctx, SessionOpenRequest{SessionID: "se-1", Provider: "claude", Cwd: t.TempDir(), Reason: "create", Purpose: "interactive"})
	if err != nil {
		t.Fatalf("session.open.before: %v", err)
	}
	if launch.Env["PLUGIN_ENV"] != "on" || len(launch.Wrap) != 1 || launch.Wrap[0] != "/usr/bin/env" || len(launch.AppendSystemPrompt) != 1 {
		t.Fatalf("unexpected launch: %+v", launch)
	}
	toolServer, ok := launch.McpServers["plugin-fake-runtime"]
	if !ok || toolServer.Type != "http" || !strings.HasPrefix(toolServer.URL, srv.URL+ToolsPathPrefix) {
		t.Fatalf("expected plugin tool MCP server, got %+v", launch.McpServers)
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &sdkmcp.StreamableClientTransport{Endpoint: toolServer.URL}, nil)
	if err != nil {
		t.Fatalf("mcp connect: %v", err)
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "add" {
		t.Fatalf("list tools: %+v %v", tools, err)
	}
	callRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{Name: "add", Arguments: map[string]any{"a": 2, "b": 3}})
	if err != nil {
		t.Fatalf("call tool: %v", err)
	}
	if text := callRes.Content[0].(*sdkmcp.TextContent).Text; text != "5 (session se-1)" {
		t.Fatalf("unexpected tool result %q", text)
	}
	_ = session.Close()

	// Logs keep stdout, stderr and lifecycle lines.
	logs, err := mgr.Logs(p.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	joined := ""
	for _, l := range logs {
		joined += l.Stream + ":" + l.Text + "\n"
	}
	for _, want := range []string{"stderr:fake plugin booted", "stdout:plain stdout line", "kaji:ready"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("log tail missing %q:\n%s", want, joined)
		}
	}

	// hooks.changed / tunnel_providers.changed / worktree_manager.changed update contributions without a new ready.
	host.mu.Lock()
	changesBefore := host.changes
	host.mu.Unlock()
	if _, err := mgr.InvokeContext(ctx, p.ID, "rehook", nil); err != nil {
		t.Fatalf("rehook: %v", err)
	}
	c := mgr.process(p.ID).contributions()
	if !c.hasHook(HookTerminalCreateBefore) || len(c.TunnelProviders) != 0 || c.WorktreeManager == nil || !c.WorktreeManager.HasRemove {
		t.Fatalf("runtime contribution changes not applied: %+v", c)
	}
	if len(mgr.participants(HookTerminalCreateBefore)) != 1 {
		t.Fatal("expected the plugin to answer terminal.create.before after hooks.changed")
	}
	host.mu.Lock()
	if host.changes < changesBefore+3 {
		t.Fatalf("expected a contributions-changed callback per message, got %d -> %d", changesBefore, host.changes)
	}
	host.mu.Unlock()

	// Reload restarts the process; disabling the global switch stops it and drops its tools.
	if _, err := mgr.Reload(p.ID); err != nil {
		t.Fatalf("reload: %v", err)
	}
	waitFor(t, "plugin running after reload", func() bool { s, _ := mgr.status(p); return s == protocol.PluginStatusRunning })
	mgr.SetGlobalEnabled(false)
	if mgr.process(p.ID) != nil {
		t.Fatal("plugin still running after the global switch turned off")
	}
	if len(mgr.TunnelProviders()) != 0 || len(mgr.UsageSnapshots(ctx)) != 0 {
		t.Fatal("contributions survived the global switch")
	}
	if err := mgr.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Logs(p.ID, 0); err == nil {
		t.Fatal("expected logs to be gone after removal")
	}
}

func TestPluginStartFailureIsReported(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	dir := t.TempDir()
	manifest := "id: broken\nserver:\n  command: [\"kaji-no-such-binary-xyz\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := mgr.InstallFromDirectory(dir)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if p.Status != protocol.PluginStatusFailed || !strings.Contains(p.StatusError, "not found on PATH") {
		t.Fatalf("expected failed status, got %q %q", p.Status, p.StatusError)
	}
}

func TestKeepSelectedWrap(t *testing.T) {
	w, err := keepSelectedWrap(nil, []string{"/usr/bin/sandbox", "--profile", "session"})
	if err != nil || len(w) != 3 {
		t.Fatalf("first wrap: %v %v", w, err)
	}
	if same, err := keepSelectedWrap(w, nil); err != nil || len(same) != 3 {
		t.Fatalf("omitted wrap must keep the selection: %v %v", same, err)
	}
	if _, err := keepSelectedWrap(w, []string{"/usr/bin/sandbox", "--profile", "other"}); err == nil {
		t.Fatal("expected a different wrap to fail")
	}
	if _, err := keepSelectedWrap(nil, []string{"sandbox"}); err == nil {
		t.Fatal("expected a relative wrap executable to fail")
	}
	if got := ApplyLaunchWrap(w, []string{"claude", "-p"}); strings.Join(got, " ") != "/usr/bin/sandbox --profile session claude -p" {
		t.Fatalf("unexpected wrapped argv %v", got)
	}
}

func TestNotificationLimits(t *testing.T) {
	l := newNotificationLimiter()
	now := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return now }
	if got := l.admit("p", "k"); got != NotificationSent {
		t.Fatalf("first send: %s", got)
	}
	if got := l.admit("p", "k"); got != NotificationDeduplicated {
		t.Fatalf("duplicate key: %s", got)
	}
	for i := 0; i < 9; i++ {
		if got := l.admit("p", ""); got != NotificationSent {
			t.Fatalf("burst send %d: %s", i, got)
		}
	}
	if got := l.admit("p", ""); got != NotificationRateLimited {
		t.Fatalf("expected rate limit after burst, got %s", got)
	}
	now = now.Add(6 * time.Second)
	if got := l.admit("p", ""); got != NotificationSent {
		t.Fatalf("expected refill after 6s, got %s", got)
	}
	now = now.Add(61 * time.Second)
	if got := l.admit("p", "k"); got != NotificationSent {
		t.Fatalf("dedup window should expire, got %s", got)
	}

	long := strings.Repeat("x", 300)
	n, err := ValidateNotification(NotificationInput{Title: long, Body: strings.Repeat("y", 900)})
	if err != nil || len([]rune(n.Title)) != maxNotificationTitleChars || len([]rune(n.Body)) != maxNotificationBodyChars {
		t.Fatalf("truncation failed: %d %d %v", len(n.Title), len(n.Body), err)
	}
	if _, err := ValidateNotification(NotificationInput{Title: " "}); err == nil {
		t.Fatal("expected empty title to fail")
	}
	if _, err := ValidateNotification(NotificationInput{Title: "t", Open: &protocol.PluginNotificationOpen{Type: "url"}}); err == nil {
		t.Fatal("expected unknown open target to fail")
	}
	if _, err := ValidateNotification(NotificationInput{Title: "t", Data: map[string]any{"blob": strings.Repeat("z", 2000)}}); err == nil {
		t.Fatal("expected oversized data to fail")
	}
}

func TestParseSource(t *testing.T) {
	cases := []struct {
		in                             string
		kind, remote, subdir, pkg, ver string
	}{
		{"git:acme/review", "git", "https://github.com/acme/review.git", "", "", ""},
		{"github:acme/mono:plugins/review", "git", "https://github.com/acme/mono.git", "plugins/review", "", ""},
		{"https://gitlab.com/group/repo.git", "git", "https://gitlab.com/group/repo.git", "", "", ""},
		{"git://git.example.com/acme/review.git", "git", "git://git.example.com/acme/review.git", "", "", ""},
		{"alice@git.corp:team/review.git", "git", "alice@git.corp:team/review.git", "", "", ""},
		{"git:git@github.com:acme/review.git", "git", "git@github.com:acme/review.git", "", "", ""},
		{"npm:@acme/kaji-plugin@1.2.0", "npm", "", "", "@acme/kaji-plugin", "1.2.0"},
		{"npm:kaji-plugin", "npm", "", "", "kaji-plugin", ""},
		{"/opt/plugins/demo", "directory", "", "", "", ""},
	}
	for _, c := range cases {
		got, err := ParseSource(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if got.Kind != c.kind || got.Remote != c.remote || got.Subdir != c.subdir || got.Package != c.pkg || got.Version != c.ver {
			t.Fatalf("%s: unexpected %+v", c.in, got)
		}
	}
	if _, err := ParseSource("git:only-owner"); err == nil {
		t.Fatal("expected invalid git source to fail")
	}
	if _, err := ParseSource("git:a/b:../escape"); err == nil {
		t.Fatal("expected escaping subdir to fail")
	}
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Demo", "GIT_AUTHOR_EMAIL=demo@example.test", "GIT_COMMITTER_NAME=Demo", "GIT_COMMITTER_EMAIL=demo@example.test")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestGitSourceInstallPreviewApply(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	mgr, _ := newTestManager(t)
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q", "-b", "main")
	sub := filepath.Join(repo, "plugins", "review")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(version string) {
		manifest := "id: review\nname: Review\nversion: " + version + "\nbuild:\n  - [\"sh\", \"-c\", \"echo built > build.txt\"]\n"
		if err := os.WriteFile(filepath.Join(sub, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-q", "-m", "v"+version)
	}
	write("1.0.0")
	first := gitRun(t, repo, "rev-parse", "HEAD")

	p, err := mgr.installGitForTest(repo, "plugins/review")
	if err != nil {
		t.Fatalf("install git: %v", err)
	}
	if p.ID != "review" || p.Source != "git" || p.Installation == nil || p.Installation.Revision != first || p.Installation.Subdir != "plugins/review" {
		t.Fatalf("unexpected installed plugin: %+v %+v", p, p.Installation)
	}
	if b, err := os.ReadFile(filepath.Join(p.Path, "build.txt")); err != nil || strings.TrimSpace(string(b)) != "built" {
		t.Fatalf("build step did not run: %q %v", b, err)
	}
	if !mgr.ownsPath(p.Installation.Root) {
		t.Fatalf("managed checkout %q is outside the plugins root", p.Installation.Root)
	}

	previews, err := mgr.PreviewUpdates(context.Background(), protocol.PluginUpdatePreviewRequest{PluginID: "review"})
	if err != nil || len(previews) != 1 || previews[0].Outcome != "up_to_date" {
		t.Fatalf("expected up_to_date, got %+v %v", previews, err)
	}

	write("1.1.0")
	second := gitRun(t, repo, "rev-parse", "HEAD")
	previews, err = mgr.PreviewUpdates(context.Background(), protocol.PluginUpdatePreviewRequest{PluginID: "review"})
	if err != nil || len(previews) != 1 || previews[0].Outcome != "available" || previews[0].Proposal == nil || previews[0].Proposal.TargetRevision != second {
		t.Fatalf("expected available update to %s, got %+v %v", second, previews, err)
	}

	stale := *previews[0].Proposal
	stale.ExpectedRevision = "0000000"
	if res := mgr.ApplyUpdates(context.Background(), []protocol.PluginUpdateProposal{stale}); res[0].Outcome != "stale" {
		t.Fatalf("expected stale outcome, got %+v", res[0])
	}
	res := mgr.ApplyUpdates(context.Background(), []protocol.PluginUpdateProposal{*previews[0].Proposal})
	if res[0].Outcome != "updated" || res[0].Plugin == nil || res[0].Plugin.Version != "1.1.0" || res[0].Plugin.Installation.Revision != second {
		t.Fatalf("unexpected apply result: %+v", res[0])
	}

	root := res[0].Plugin.Installation.Root
	if err := mgr.Remove("review"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("managed checkout should be deleted on remove: %v", err)
	}
}

// installGitForTest installs a local repository subdirectory, the same path InstallSource takes for git:owner/repo:subdir.
func (m *Manager) installGitForTest(repo, subdir string) (protocol.PluginManifest, error) {
	ctx := context.Background()
	remote := "file://" + repo
	st, err := m.stageGit(ctx, remote, "", subdir, "")
	if err != nil {
		return protocol.PluginManifest{}, err
	}
	id := m.resolveInstallID("", st.manifest)
	return m.activate(st, id, &protocol.PluginInstallation{Kind: "git", Spec: remote, Remote: remote, Subdir: subdir}, true)
}

func TestScriptHooksRespectGlobalSwitch(t *testing.T) {
	mgr, _ := newTestManager(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncat >/dev/null\necho '{\"env\":{\"FROM_SCRIPT\":\"1\"},\"wrap\":[\"/usr/bin/env\"]}'\n"
	if err := os.WriteFile(filepath.Join(dir, "hooks", "terminal.create.before.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte("id: term-hook\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	req := TerminalCreateRequest{WorkspaceID: "ws-1", Cwd: dir, Source: "client"}
	out, err := mgr.TerminalCreateBefore(context.Background(), req)
	if err != nil || len(out.Env) != 0 || len(out.Wrap) != 0 {
		t.Fatalf("hook ran while plugins are globally disabled: %+v %v", out, err)
	}
	mgr.SetGlobalEnabled(true)
	out, err = mgr.TerminalCreateBefore(context.Background(), req)
	if err != nil || out.Env["FROM_SCRIPT"] != "1" || len(out.Wrap) != 1 {
		t.Fatalf("script hook result not applied: %+v %v", out, err)
	}

	failing := "#!/bin/sh\necho refused >&2\nexit 3\n"
	if err := os.WriteFile(filepath.Join(dir, "hooks", "terminal.create.before.sh"), []byte(failing), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.TerminalCreateBefore(context.Background(), req); err == nil || !strings.Contains(err.Error(), "Plugin term-hook terminal.create.before failed") || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("expected refusal naming the plugin, got %v", err)
	}
}

func TestScaffoldWritesInstallablePlugin(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "My-Plugin")
	files, err := Scaffold(dir, "")
	if err != nil || len(files) != 2 {
		t.Fatalf("scaffold: %v %v", files, err)
	}
	m, err := loadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "my-plugin" || m.Server == nil || strings.Join(m.Server.Command, " ") != "node server.mjs" || len(m.Panels) != 1 || len(m.Buttons) != 1 || len(m.Settings) != 1 {
		t.Fatalf("unexpected scaffold manifest: %+v", m)
	}
	if _, err := Scaffold(dir, ""); err == nil {
		t.Fatal("scaffold must not overwrite existing files")
	}
}

func TestConcurrentStartSpawnsOneProcess(t *testing.T) {
	mgr, _ := newTestManager(t)
	p, err := mgr.InstallFromDirectory(writeFakePluginDir(t))
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	mgr.InitGlobalEnabled(true)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = mgr.startPlugin(p)
		}()
	}
	wg.Wait()
	waitFor(t, "plugin running", func() bool { s, _ := mgr.status(p); return s == protocol.PluginStatusRunning })
	logs, _ := mgr.Logs(p.ID, 0)
	loads := 0
	for _, l := range logs {
		if l.Stream == "kaji" && strings.HasPrefix(l.Text, "loading: ") {
			loads++
		}
	}
	if loads != 1 {
		t.Fatalf("expected one plugin process, saw %d starts", loads)
	}
}

func TestDuplicateRepliesDoNotBlockReadLoop(t *testing.T) {
	proc := &pluginProcess{pluginID: "dup", logs: &logRing{}, pending: map[string]chan processReply{}}
	ch := make(chan processReply, 1)
	proc.pending["req-1"] = ch
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 3; i++ {
			proc.handle(processMessage{Type: "result", RequestID: "req-1", Output: json.RawMessage(fmt.Sprint(i))})
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a duplicate reply blocked the read loop")
	}
	if r := <-ch; string(r.output) != "0" {
		t.Fatalf("expected the first reply to win, got %s", r.output)
	}
}

func TestSyncProvidersRegistersMuseOverMSP(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := NewManager(st)
	m.SeedBuiltins()
	reg := providers.NewRegistry(protocol.DaemonConfig{})

	if _, err := m.SetEnabled("muse-provider", true); err != nil {
		t.Fatal(err)
	}
	m.SyncProviders(reg, protocol.DaemonConfig{})
	p, ok := reg.Get("muse")
	if !ok {
		t.Fatal("muse provider not registered")
	}
	if _, isMuse := p.(*providers.MuseProvider); !isMuse {
		t.Fatalf("muse must speak MSP, got %T", p)
	}

	if _, err := m.SetEnabled("muse-provider", false); err != nil {
		t.Fatal(err)
	}
	m.SyncProviders(reg, protocol.DaemonConfig{})
	if _, ok := reg.Get("muse"); ok {
		t.Fatal("disabling the plugin must unregister muse")
	}
}
