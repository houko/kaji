//go:build !js

package session

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// launchRecordingProvider captures the launch state of every turn.
type launchRecordingProvider struct {
	mu    sync.Mutex
	turns []providers.TurnRequest
	wrap  bool
}

func (p *launchRecordingProvider) ID() string { return "recorder" }
func (p *launchRecordingProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "recorder", Label: "Recorder", Status: protocol.ProviderStatusReady}
}
func (p *launchRecordingProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{SupportsMcpServers: true}
}
func (p *launchRecordingProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.turns = append(p.turns, req)
	p.mu.Unlock()
	sink.OnAssistantDelta("ok")
	return providers.TurnResult{LastText: "ok", Persistence: &protocol.SessionPersistenceHandle{Provider: "recorder", ProviderSessionID: "s-1"}}, nil
}
func (p *launchRecordingProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (p *launchRecordingProvider) SupportsLaunchWrap() bool { return p.wrap }

type fakeHooks struct {
	mu       sync.Mutex
	reasons  []string
	created  []string
	finished []map[string]any
	wrap     []string
}

func (h *fakeHooks) BeforeCreate(ctx context.Context, req *protocol.CreateSessionRequest) (map[string]string, error) {
	req.Config.Title = "Hooked title"
	return map[string]string{"CREATE_ONLY": "1"}, nil
}
func (h *fakeHooks) AfterCreate(snap protocol.SessionSnapshot) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.created = append(h.created, snap.ID)
}
func (h *fakeHooks) BeforeOpen(ctx context.Context, snap protocol.SessionSnapshot, reason string, env map[string]string) (OpenLaunch, error) {
	h.mu.Lock()
	h.reasons = append(h.reasons, reason)
	wrap := h.wrap
	h.mu.Unlock()
	merged := map[string]string{"OPEN": reason}
	for k, v := range env {
		merged[k] = v
	}
	return OpenLaunch{
		Env:                merged,
		Wrap:               wrap,
		AppendSystemPrompt: []string{"Follow the team guide."},
		McpServers:         map[string]protocol.McpServerConfig{"plugin-demo": {Type: "http", URL: "http://127.0.0.1:1/mcp/plugin-tools/x"}},
	}, nil
}
func (h *fakeHooks) BeforeTurn(ctx context.Context, snap protocol.SessionSnapshot, turnID string, prompt TurnPrompt) TurnPromptResult {
	return TurnPromptResult{Text: prompt.Text}
}
func (h *fakeHooks) BeforePermission(ctx context.Context, snap protocol.SessionSnapshot, req protocol.SessionPermissionRequest, action PermissionAction) (PermissionVerdict, bool) {
	return PermissionVerdict{}, false
}
func (h *fakeHooks) TurnFinished(snap protocol.SessionSnapshot, turnID string, outcome map[string]any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.finished = append(h.finished, outcome)
}
func (h *fakeHooks) Archived(snap protocol.SessionSnapshot) {}

func waitPluginSessionIdle(t *testing.T, mgr *Manager, id string) protocol.SessionSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if snap, ok := mgr.Get(id); ok && snap.Status != protocol.SessionStatusRunning && snap.Status != protocol.SessionStatusInitializing {
			return snap
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("session %s did not finish", id)
	return protocol.SessionSnapshot{}
}

func TestSessionPluginLifecycleHooks(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	prov := &launchRecordingProvider{wrap: true}
	reg.Register(prov)
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	hooks := &fakeHooks{wrap: []string{"/usr/bin/env"}}
	mgr.SetLifecycleHooks(hooks)

	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "recorder", SystemPrompt: "Base prompt"}, Prompt: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if ag.Title != "Hooked title" {
		t.Fatalf("session.create.before config change not saved: %q", ag.Title)
	}
	waitPluginSessionIdle(t, mgr, ag.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "second"}); err != nil {
		t.Fatal(err)
	}
	waitPluginSessionIdle(t, mgr, ag.ID)

	prov.mu.Lock()
	turns := append([]providers.TurnRequest(nil), prov.turns...)
	prov.mu.Unlock()
	if len(turns) != 2 {
		t.Fatalf("expected 2 turns, got %d", len(turns))
	}
	first, second := turns[0], turns[1]
	if first.LaunchEnv["CREATE_ONLY"] != "1" || first.LaunchEnv["OPEN"] != "create" {
		t.Fatalf("first launch env wrong: %+v", first.LaunchEnv)
	}
	if _, ok := second.LaunchEnv["CREATE_ONLY"]; ok || second.LaunchEnv["OPEN"] != "resume" {
		t.Fatalf("create env must apply to the first launch only: %+v", second.LaunchEnv)
	}
	if len(first.Wrap) != 1 || first.Wrap[0] != "/usr/bin/env" {
		t.Fatalf("wrap not passed to the provider: %+v", first.Wrap)
	}
	if first.SystemPrompt != "Base prompt\n\nFollow the team guide." {
		t.Fatalf("system prompt not appended: %q", first.SystemPrompt)
	}
	if _, ok := first.McpServers["plugin-demo"]; !ok {
		t.Fatalf("plugin MCP servers not attached: %+v", first.McpServers)
	}
	hooks.mu.Lock()
	if len(hooks.created) != 1 || len(hooks.finished) != 2 || hooks.finished[0]["kind"] != "completed" {
		t.Fatalf("after hooks not fired: created=%v finished=%v", hooks.created, hooks.finished)
	}
	hooks.mu.Unlock()

	// A provider without launch wrap support fails closed instead of running unwrapped.
	prov.wrap = false
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "third"}); err != nil {
		t.Fatal(err)
	}
	snap := waitPluginSessionIdle(t, mgr, ag.ID)
	if !strings.Contains(snap.LastError, "launch_wrap_unsupported") {
		t.Fatalf("expected launch_wrap_unsupported, got %q (status %s)", snap.LastError, snap.Status)
	}
	prov.mu.Lock()
	if len(prov.turns) != 2 {
		t.Fatalf("an unsupported wrap must not start the harness, got %d turns", len(prov.turns))
	}
	prov.mu.Unlock()

	// Plugin timeline cards.
	row, err := mgr.AppendPluginTimeline(protocol.SessionTimelineAppendRequest{SessionID: ag.ID, PluginID: "demo-plugin", Title: "Deploy", Text: "Preview ready", Data: map[string]any{"url": "https://preview.example.test"}})
	if err != nil {
		t.Fatal(err)
	}
	if row.Item.Type != protocol.TimelinePlugin || row.Item.PluginID != "demo-plugin" || row.Item.Title != "Deploy" {
		t.Fatalf("unexpected plugin row: %+v", row.Item)
	}
	if _, err := mgr.AppendPluginTimeline(protocol.SessionTimelineAppendRequest{SessionID: ag.ID, PluginID: "demo-plugin"}); err == nil {
		t.Fatal("expected an empty card to be rejected")
	}
}
