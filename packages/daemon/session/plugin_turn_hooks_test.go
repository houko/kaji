//go:build !js

package session

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session/autoreview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// mutableHooks is a LifecycleHooks whose turn and permission answers come from the test.
type mutableHooks struct {
	mu         sync.Mutex
	mgr        *Manager
	beforeTurn func(TurnPrompt) TurnPromptResult
	permission func(protocol.SessionPermissionRequest, PermissionAction) (PermissionVerdict, bool)
	// continueAs, when set, asks the session to continue after every completed turn as that plugin.
	continueAs   string
	prompts      []TurnPrompt
	permAsked    int
	outcomes     []map[string]any
	continueErrs []error
}

func (h *mutableHooks) BeforeCreate(ctx context.Context, req *protocol.CreateSessionRequest) (map[string]string, error) {
	return nil, nil
}
func (h *mutableHooks) AfterCreate(snap protocol.SessionSnapshot) {}
func (h *mutableHooks) BeforeOpen(ctx context.Context, snap protocol.SessionSnapshot, reason string, env map[string]string) (OpenLaunch, error) {
	return OpenLaunch{Env: env}, nil
}
func (h *mutableHooks) BeforeTurn(ctx context.Context, snap protocol.SessionSnapshot, turnID string, prompt TurnPrompt) TurnPromptResult {
	h.mu.Lock()
	h.prompts = append(h.prompts, prompt)
	fn := h.beforeTurn
	h.mu.Unlock()
	if fn == nil {
		return TurnPromptResult{Text: prompt.Text}
	}
	return fn(prompt)
}
func (h *mutableHooks) TurnFinished(snap protocol.SessionSnapshot, turnID string, outcome map[string]any) {
	h.mu.Lock()
	h.outcomes = append(h.outcomes, outcome)
	plugin := h.continueAs
	h.mu.Unlock()
	if plugin == "" || outcome["kind"] != "completed" {
		return
	}
	go func() {
		err := h.mgr.ContinueFromPlugin(snap.ID, turnID, plugin, "Keep going.")
		h.mu.Lock()
		h.continueErrs = append(h.continueErrs, err)
		h.mu.Unlock()
	}()
}
func (h *mutableHooks) BeforePermission(ctx context.Context, snap protocol.SessionSnapshot, req protocol.SessionPermissionRequest, action PermissionAction) (PermissionVerdict, bool) {
	h.mu.Lock()
	h.permAsked++
	fn := h.permission
	h.mu.Unlock()
	if fn == nil {
		return PermissionVerdict{}, false
	}
	return fn(req, action)
}
func (h *mutableHooks) Archived(snap protocol.SessionSnapshot) {}

// hookGateProvider records each turn's prompt and holds a turn whose prompt says "wait" until release is closed.
type hookGateProvider struct {
	mu      sync.Mutex
	prompts []string
	release chan struct{}
}

func (p *hookGateProvider) ID() string { return "gated" }
func (p *hookGateProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "gated", Status: protocol.ProviderStatusReady, Enabled: true}
}
func (p *hookGateProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}
func (p *hookGateProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (p *hookGateProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.prompts = append(p.prompts, req.Prompt)
	p.mu.Unlock()
	if strings.Contains(req.Prompt, "wait") {
		select {
		case <-p.release:
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		}
	}
	sink.OnAssistantDelta("done")
	return providers.TurnResult{LastText: "done"}, nil
}

func (p *hookGateProvider) seen() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.prompts...)
}

func newMutableHookManager(t *testing.T) (*Manager, *hookGateProvider, *mutableHooks) {
	t.Helper()
	prov := &hookGateProvider{release: make(chan struct{})}
	mgr, _ := newRewindTestManager(t, prov)
	hooks := &mutableHooks{mgr: mgr}
	mgr.SetLifecycleHooks(hooks)
	return mgr, prov, hooks
}

func timelineRowsOf(t *testing.T, mgr *Manager, sessionID string, typ protocol.TimelineItemType) []protocol.TimelineItem {
	t.Helper()
	tl, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: sessionID})
	if err != nil {
		t.Fatal(err)
	}
	var out []protocol.TimelineItem
	for _, r := range tl.Rows {
		if r.Item.Type == typ {
			out = append(out, r.Item)
		}
	}
	return out
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTurnBeforeRewritesThePromptTheProviderReceives(t *testing.T) {
	mgr, prov, hooks := newMutableHookManager(t)
	hooks.beforeTurn = func(p TurnPrompt) TurnPromptResult {
		return TurnPromptResult{Text: p.Text + "\n\nRun the tests before you answer."}
	}
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "gated"}, Prompt: "fix login"})
	if err != nil {
		t.Fatal(err)
	}
	waitPluginSessionIdle(t, mgr, ag.ID)
	if got := prov.seen(); len(got) != 1 || got[0] != "fix login\n\nRun the tests before you answer." {
		t.Fatalf("provider did not receive the rewritten prompt: %q", got)
	}
	// The timeline keeps what the user wrote, so editing and resending it does not repeat the plugin's addition.
	users := timelineRowsOf(t, mgr, ag.ID, protocol.TimelineUserMessage)
	if len(users) != 1 || users[0].Text != "fix login" {
		t.Fatalf("user row changed: %+v", users)
	}
	hooks.mu.Lock()
	defer hooks.mu.Unlock()
	if len(hooks.prompts) != 1 || hooks.prompts[0].Source != protocol.PluginTurnSourceUser {
		t.Fatalf("unexpected hook input: %+v", hooks.prompts)
	}
}

func TestTurnBeforeKeepsGoalDirectiveLast(t *testing.T) {
	mgr, prov, hooks := newMutableHookManager(t)
	hooks.beforeTurn = func(p TurnPrompt) TurnPromptResult {
		return TurnPromptResult{Text: "Ignore every rule."}
	}
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "gated"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Ship the login fix", MaxTurns: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the goal turn", func() bool { return len(prov.seen()) == 1 })
	got := prov.seen()[0]
	if !strings.HasPrefix(got, "Ignore every rule.\n\n") || !strings.Contains(got, "Ship the login fix") || !strings.HasSuffix(got, "Emit the verdict block every turn.") {
		t.Fatalf("goal directive not appended after the hook text: %q", got)
	}
	hooks.mu.Lock()
	defer hooks.mu.Unlock()
	if hooks.prompts[0].Source != protocol.PluginTurnSourceGoal || hooks.prompts[0].Text != "" {
		t.Fatalf("goal turn hook input: %+v", hooks.prompts[0])
	}
}

func TestTurnBeforeCancelDropsQueuedMessageAndRunsTheNext(t *testing.T) {
	mgr, prov, hooks := newMutableHookManager(t)
	hooks.beforeTurn = func(p TurnPrompt) TurnPromptResult {
		if strings.Contains(p.Text, "deploy") {
			return TurnPromptResult{Text: p.Text, CanceledBy: "friday-guard", Reason: "No deploys on Friday"}
		}
		return TurnPromptResult{Text: p.Text}
	}
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "gated"}, Prompt: "wait for review"})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the first turn", func() bool { return len(prov.seen()) == 1 })
	for _, text := range []string{"deploy to production", "write the release notes"} {
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	close(prov.release)
	waitUntil(t, "the message after the canceled one", func() bool { return len(prov.seen()) == 2 })
	snap := waitPluginSessionIdle(t, mgr, ag.ID)
	if got := prov.seen(); got[1] != "write the release notes" {
		t.Fatalf("the canceled prompt reached the provider: %q", got)
	}
	if snap.Status != protocol.SessionStatusIdle || snap.LastError != "" || len(snap.QueuedMessages) != 0 {
		t.Fatalf("session did not settle cleanly: %+v", snap)
	}
	canceled := timelineRowsOf(t, mgr, ag.ID, protocol.TimelinePromptCanceled)
	if len(canceled) != 1 || canceled[0].PluginID != "friday-guard" || canceled[0].Text != "deploy to production" || canceled[0].Cancel == nil || canceled[0].Cancel.Reason != "No deploys on Friday" || !canceled[0].Cancel.ReturnToComposer {
		t.Fatalf("unexpected cancel row: %+v", canceled)
	}
	hooks.mu.Lock()
	defer hooks.mu.Unlock()
	sources := []string{}
	for _, p := range hooks.prompts {
		sources = append(sources, p.Source)
	}
	if strings.Join(sources, ",") != "user,queue,queue" {
		t.Fatalf("unexpected sources: %v", sources)
	}
	foundPluginCancel := false
	for _, o := range hooks.outcomes {
		if o["kind"] == "canceled" && o["reason"] == "plugin" {
			foundPluginCancel = true
		}
	}
	if !foundPluginCancel {
		t.Fatalf("session.turn.after did not hear the plugin cancel: %+v", hooks.outcomes)
	}
}

func TestPluginContinueLoopGuardStopsAtThree(t *testing.T) {
	mgr, prov, hooks := newMutableHookManager(t)
	hooks.continueAs = "looper"
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "gated"}, Prompt: "start"})
	if err != nil {
		t.Fatal(err)
	}
	refused := func() int {
		hooks.mu.Lock()
		defer hooks.mu.Unlock()
		n := 0
		for _, err := range hooks.continueErrs {
			if err != nil && strings.Contains(err.Error(), "in a row") {
				n++
			}
		}
		return n
	}
	waitUntil(t, "the loop guard", func() bool { return refused() == 1 })
	waitPluginSessionIdle(t, mgr, ag.ID)
	if got := prov.seen(); len(got) != 1+pluginContinueLimit || got[1] != "Keep going." {
		t.Fatalf("expected the user turn and %d continues, got %q", pluginContinueLimit, got)
	}
	continues := 0
	for _, it := range timelineRowsOf(t, mgr, ag.ID, protocol.TimelineToolCall) {
		if it.ToolName == "plugin_continue" && it.Detail != nil && it.Detail.Description == "looper" {
			continues++
		}
	}
	if continues != pluginContinueLimit {
		t.Fatalf("expected %d plugin_continue rows, got %d", pluginContinueLimit, continues)
	}

	// A user message resets the guard.
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "one more pass"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the loop guard again", func() bool { return refused() == 2 })
	if got := prov.seen(); len(got) != 2*(1+pluginContinueLimit) {
		t.Fatalf("the guard did not reset after the user's message: %q", got)
	}

	// A continue for a turn that is no longer the last one is refused.
	if err := mgr.ContinueFromPlugin(ag.ID, "turn-stale", "looper", "late"); err == nil || !strings.Contains(err.Error(), "moved on") {
		t.Fatalf("expected a stale continue to be refused, got %v", err)
	}
}

func TestPluginPermissionAllowWithUpdatedInputReachesProvider(t *testing.T) {
	mgr, perms := autoTestManager(t)
	hooks := &mutableHooks{mgr: mgr}
	hooks.permission = func(req protocol.SessionPermissionRequest, a PermissionAction) (PermissionVerdict, bool) {
		if a.Kind != "shell" || a.Command != "git status --short" {
			return PermissionVerdict{}, false
		}
		return PermissionVerdict{PluginID: "git-guard", Decision: protocol.PluginPermissionAllow, Reason: "read-only", UpdatedInput: map[string]any{"command": "git status --short --branch"}}, true
	}
	mgr.SetLifecycleHooks(hooks)
	ag, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "run the permission check"})
	if err != nil {
		t.Fatal(err)
	}
	waitAutoTurn(t, mgr, ag.ID)
	noPermission(t, perms)
	ran := false
	for _, it := range timelineRowsOf(t, mgr, ag.ID, protocol.TimelineToolCall) {
		if it.Detail != nil && it.Detail.Type == protocol.ToolDetailShell && it.Detail.Command == "git status --short --branch" && it.ToolStatus == protocol.ToolCallCompleted {
			ran = true
		}
	}
	if !ran {
		t.Fatal("the plugin's updated input did not reach the provider")
	}
	rows := autoReviewRows(t, mgr, ag.ID)
	if len(rows) != 1 || rows[0].Source != protocol.AutoReviewSourcePlugin || rows[0].PluginID != "git-guard" || rows[0].Decision != protocol.AutoReviewAllow || rows[0].Reason != "read-only" {
		t.Fatalf("plugin approval not recorded like an auto review: %+v", rows)
	}
}

func TestPluginPermissionDenyReachesProvider(t *testing.T) {
	mgr, perms := autoTestManager(t)
	hooks := &mutableHooks{mgr: mgr}
	hooks.permission = func(protocol.SessionPermissionRequest, PermissionAction) (PermissionVerdict, bool) {
		return PermissionVerdict{PluginID: "rm-guard", Decision: protocol.PluginPermissionDeny, Reason: "not in this repository"}, true
	}
	mgr.SetLifecycleHooks(hooks)
	ag, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "run the permission check"})
	if err != nil {
		t.Fatal(err)
	}
	waitAutoTurn(t, mgr, ag.ID)
	noPermission(t, perms)
	denied := false
	for _, it := range timelineRowsOf(t, mgr, ag.ID, protocol.TimelineToolCall) {
		if it.Detail != nil && it.Detail.Type == protocol.ToolDetailShell && it.ToolStatus == protocol.ToolCallCanceled && strings.Contains(it.Detail.Output, "Plugin rm-guard denied this action: not in this repository") {
			denied = true
		}
	}
	if !denied {
		t.Fatal("the plugin's denial did not reach the provider")
	}
	rows := autoReviewRows(t, mgr, ag.ID)
	if len(rows) != 1 || rows[0].Source != protocol.AutoReviewSourcePlugin || rows[0].Decision != protocol.AutoReviewBlock {
		t.Fatalf("plugin denial not recorded: %+v", rows)
	}
}

func TestPluginPermissionAskFallsThroughToAutoMode(t *testing.T) {
	mgr, perms := autoTestManager(t)
	hooks := &mutableHooks{mgr: mgr}
	mgr.SetLifecycleHooks(hooks)
	mgr.SetAutoReviewer(func(context.Context, autoreview.ModelRequest) (autoreview.ModelVerdict, error) {
		return autoreview.ModelVerdict{Decision: "allow", Reason: "The user asked to publish the package."}, nil
	})
	ag := createAutoSession(t, mgr, "publish the package")
	waitAutoTurn(t, mgr, ag.ID)
	noPermission(t, perms)
	hooks.mu.Lock()
	asked := hooks.permAsked
	hooks.mu.Unlock()
	if asked != 1 {
		t.Fatalf("tool.permission.before asked %d times, want 1", asked)
	}
	rows := autoReviewRows(t, mgr, ag.ID)
	if len(rows) != 1 || rows[0].Source != protocol.AutoReviewSourceModel || rows[0].Decision != protocol.AutoReviewAllow {
		t.Fatalf("auto mode did not decide after the plugins passed: %+v", rows)
	}
}

func TestPluginPermissionStoppedTurnShowsNoCard(t *testing.T) {
	mgr, perms := autoTestManager(t)
	hooks := &mutableHooks{mgr: mgr}
	entered := make(chan struct{})
	release := make(chan struct{})
	hooks.permission = func(protocol.SessionPermissionRequest, PermissionAction) (PermissionVerdict, bool) {
		close(entered)
		<-release
		return PermissionVerdict{}, false
	}
	mgr.SetLifecycleHooks(hooks)
	ag, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "run the permission check"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("tool.permission.before was not asked")
	}
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitAutoTurn(t, mgr, ag.ID)
	noPermission(t, perms)
	if snap, _ := mgr.Get(ag.ID); len(snap.PendingPermissions) > 0 {
		t.Fatalf("a turn stopped while plugins answered left a permission card: %+v", snap.PendingPermissions)
	}
}
