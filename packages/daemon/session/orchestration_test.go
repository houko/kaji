//go:build !js

package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// scriptedProvider records every turn request and replies "done: <first line of prompt>". A turn blocks while its session has a gate, and asks for permission when the prompt starts with "needs-permission".
type scriptedProvider struct {
	mu       sync.Mutex
	requests []providers.TurnRequest
	gates    map[string]chan struct{}
	started  chan string
	errs     map[string]error // how the turns of a session end
}

func newScriptedProvider() *scriptedProvider {
	return &scriptedProvider{gates: make(map[string]chan struct{}), started: make(chan string, 64), errs: make(map[string]error)}
}

func (p *scriptedProvider) ID() string { return "scripted" }

func (p *scriptedProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "scripted", Status: protocol.ProviderStatusReady, Enabled: true}
}

func (p *scriptedProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{SupportsMcpServers: true}
}

func (p *scriptedProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (p *scriptedProvider) gate(sessionID string) {
	p.mu.Lock()
	p.gates[sessionID] = make(chan struct{})
	p.mu.Unlock()
}

func (p *scriptedProvider) failWith(sessionID string, err error) {
	p.mu.Lock()
	p.errs[sessionID] = err
	p.mu.Unlock()
}

func (p *scriptedProvider) release(sessionID string) {
	p.mu.Lock()
	ch := p.gates[sessionID]
	delete(p.gates, sessionID)
	p.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (p *scriptedProvider) requestsFor(sessionID string) []providers.TurnRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []providers.TurnRequest
	for _, r := range p.requests {
		if r.SessionID == sessionID {
			out = append(out, r)
		}
	}
	return out
}

func (p *scriptedProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	gate := p.gates[req.SessionID]
	p.mu.Unlock()
	p.started <- req.SessionID
	if strings.HasPrefix(req.Prompt, "needs-permission") {
		if _, err := req.AskPermission(ctx, protocol.SessionPermissionRequest{ToolName: "Bash", Command: "rm -rf build"}); err != nil {
			return providers.TurnResult{}, err
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		}
	}
	p.mu.Lock()
	err := p.errs[req.SessionID]
	p.mu.Unlock()
	if err != nil {
		return providers.TurnResult{}, err
	}
	first, _, _ := strings.Cut(req.Prompt, "\n")
	sink.OnAssistantDelta("done: " + first)
	return providers.TurnResult{}, nil
}

func newOrchestrationManager(t *testing.T) (*Manager, *scriptedProvider, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	sp := newScriptedProvider()
	reg.Register(sp)
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	return mgr, sp, st
}

func waitSettled(t *testing.T, mgr *Manager, sessionID string) protocol.SessionSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if la, ok := mgr.lookup(sessionID); ok {
			la.mu.Lock()
			snap, between := la.snap, la.handover != nil // Between two turns the next message is neither queued nor running yet.
			la.mu.Unlock()
			if !between && snap.Status != protocol.SessionStatusRunning && snap.Status != protocol.SessionStatusInitializing && len(snap.QueuedMessages) == 0 {
				return snap
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	snap, _ := mgr.Get(sessionID)
	t.Fatalf("session %s did not settle: status=%s queued=%d perms=%d", sessionID, snap.Status, len(snap.QueuedMessages), len(snap.PendingPermissions))
	return snap
}

func waitStarted(t *testing.T, sp *scriptedProvider, sessionID string) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case id := <-sp.started:
			if id == sessionID {
				return
			}
		case <-timeout:
			t.Fatalf("turn for %s did not start", sessionID)
		}
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func toolRows(t *testing.T, mgr *Manager, sessionID, toolName string) []protocol.TimelineRow {
	t.Helper()
	res, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: sessionID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	var out []protocol.TimelineRow
	for _, r := range res.Rows {
		if r.Item.Type == protocol.TimelineToolCall && r.Item.ToolName == toolName {
			out = append(out, r)
		}
	}
	return out
}

func TestRuntimeMcpServerAndEnvInjection(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	var enabledFor []string
	mgr.SetRuntimeTools(RuntimeTools{
		MCPURL: "http://127.0.0.1:6767" + KajiMCPPath,
		Enabled: func(providerID string, optIn bool) bool {
			enabledFor = append(enabledFor, providerID)
			return true
		},
	})
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         t.TempDir(),
		Config: protocol.SessionConfig{
			Provider:     "scripted",
			SystemPrompt: "be terse",
			McpServers: map[string]protocol.McpServerConfig{
				"docs": {Type: "stdio", Command: "docs-mcp"},
			},
		},
		Prompt: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, ag.ID)
	reqs := sp.requestsFor(ag.ID)
	if len(reqs) != 1 {
		t.Fatalf("expected one turn, got %d", len(reqs))
	}
	req := reqs[0]
	if req.SystemPrompt != "be terse" {
		t.Fatalf("system prompt not passed: %q", req.SystemPrompt)
	}
	if _, ok := req.McpServers["docs"]; !ok {
		t.Fatalf("configured MCP server dropped: %+v", req.McpServers)
	}
	kaji, ok := req.McpServers[KajiMCPServerName]
	if !ok {
		t.Fatalf("kaji MCP server not injected: %+v", req.McpServers)
	}
	if kaji.Type != "http" || !strings.Contains(kaji.URL, "callerSessionId="+ag.ID) {
		t.Fatalf("unexpected kaji server: %+v", kaji)
	}
	token := strings.TrimPrefix(kaji.Headers["Authorization"], "Bearer ")
	if !mgr.VerifySessionToken(ag.ID, token) {
		t.Fatal("injected token does not verify")
	}
	if mgr.VerifySessionToken(ag.ID, token+"x") || mgr.VerifySessionToken("se-other", token) {
		t.Fatal("token verified for the wrong session or value")
	}
	if req.Env[EnvSessionID] != ag.ID || req.Env[EnvWorkspaceID] != "ws-1" || req.Env[EnvSessionCwd] != ag.Cwd {
		t.Fatalf("unexpected env: %+v", req.Env)
	}
	if len(enabledFor) == 0 || enabledFor[0] != "scripted" {
		t.Fatalf("policy not consulted with provider: %v", enabledFor)
	}

	// A disabled policy leaves only the configured servers.
	mgr.SetRuntimeTools(RuntimeTools{MCPURL: "http://127.0.0.1:6767" + KajiMCPPath, Enabled: func(string, bool) bool { return false }})
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "again"}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, ag.ID)
	reqs = sp.requestsFor(ag.ID)
	if _, ok := reqs[len(reqs)-1].McpServers[KajiMCPServerName]; ok {
		t.Fatal("kaji MCP server injected although the policy is off")
	}
}

func TestLaunchConfigSurvivesRestart(t *testing.T) {
	mgr, _, st := newOrchestrationManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    t.TempDir(),
		Config: protocol.SessionConfig{Provider: "scripted", SystemPrompt: "remember me"},
	})
	if err != nil {
		t.Fatal(err)
	}
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	sp := newScriptedProvider()
	reg.Register(sp)
	restarted, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, restarted, ag.ID)
	reqs := sp.requestsFor(ag.ID)
	if len(reqs) != 1 || reqs[0].SystemPrompt != "remember me" {
		t.Fatalf("system prompt lost across restart: %+v", reqs)
	}
	if err := restarted.Delete(ag.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.GetSessionLaunchConfig(ag.ID); ok {
		t.Fatal("launch config kept after delete")
	}
}

func TestCreateFromCallerMakesSubagent(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	dir := t.TempDir()
	parent, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-9", Cwd: dir, Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: parent.ID, Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	if child.ParentSessionID != parent.ID || child.WorkspaceID != "ws-9" || child.Cwd != dir {
		t.Fatalf("child not placed under caller: %+v", child)
	}
	if _, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: "se-missing", Config: protocol.SessionConfig{Provider: "scripted"}}); err == nil {
		t.Fatal("expected an error for an unknown caller")
	}
}

func TestFinishNotificationReachesCaller(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	dir := t.TempDir()
	parent, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: dir, Config: protocol.SessionConfig{Provider: "scripted", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{
		CallerSessionID: parent.ID,
		NotifyOnFinish:  true,
		Config:          protocol.SessionConfig{Provider: "scripted", Title: "Worker"},
		Prompt:          "build the parser",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, child.ID)
	waitFor(t, "finish notice", func() bool { return len(toolRows(t, mgr, parent.ID, "session_finished")) == 1 })
	waitSettled(t, mgr, parent.ID)

	row := toolRows(t, mgr, parent.ID, "session_finished")[0]
	if row.Item.Detail == nil || row.Item.Detail.SubAgentID != child.ID || row.Item.Detail.Description != "Worker" {
		t.Fatalf("unexpected notice row: %+v", row.Item.Detail)
	}
	if !strings.Contains(row.Item.Detail.Output, "done: build the parser") {
		t.Fatalf("notice lacks the child's last response: %q", row.Item.Detail.Output)
	}
	reqs := sp.requestsFor(parent.ID)
	if len(reqs) != 1 {
		t.Fatalf("caller should run one notification turn, got %d", len(reqs))
	}
	if !strings.Contains(reqs[0].Prompt, `<kaji-message kind="session-notification"`) || !strings.Contains(reqs[0].Prompt, `event="finished"`) {
		t.Fatalf("notification prompt is not marked: %q", reqs[0].Prompt)
	}
	if subs := mgr.FinishSubscriptions(parent.ID); len(subs) != 0 {
		t.Fatalf("subscription should end after the final notice: %+v", subs)
	}
}

// A session reads as settled a moment before its followers are told. A caller that gives it more work in that moment asks about the end of that work.
func TestSubscriptionMadeAsATurnEndsHearsTheNextOne(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	lead, child := createChild(t, mgr, "", "Lead"), createChild(t, mgr, "", "Alpha")
	told := make(chan struct{}, 2)
	mgr.Subscribe("caller", Listener{
		OnSessionUpdate: func(snap protocol.SessionSnapshot) {
			if snap.ID == child.ID && snap.Status == protocol.SessionStatusIdle && snap.LastAssistantText == "done: first" {
				mgr.SubscribeFinish(lead.ID, child.ID)
			}
		},
		OnTurnSettled: func(ev TurnSettled) {
			if ev.Session.ID == child.ID {
				told <- struct{}{}
			}
		},
	})
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "first"})
	<-told
	if rows := finishRows(t, mgr, lead.ID); len(rows) != 0 {
		t.Fatalf("the lead was told about the turn before it asked: %q", rows[0].Item.Detail.Output)
	}
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "second"})
	<-told
	if rows := finishRows(t, mgr, lead.ID); len(rows) != 1 || !strings.Contains(rows[0].Item.Detail.Output, "done: second") {
		t.Fatalf("the lead heard %+v about the work it gave", rows)
	}
}

// A message may reach its session late, as when a session on another computer it refers to is looked up first. A turn that ends meanwhile is not the work its sender asked about.
func TestSubscriptionOfAMessageOnItsWayHearsItsOwnTurn(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead, child := createChild(t, mgr, "", "Lead"), createChild(t, mgr, "", "Alpha")
	told := make(chan struct{}, 2)
	mgr.Subscribe("caller", Listener{OnTurnSettled: func(ev TurnSettled) {
		if ev.Session.ID == child.ID {
			told <- struct{}{}
		}
	}})
	sp.gate(child.ID)
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "first"})
	waitStarted(t, sp, child.ID)
	mgr.SetRemoteSessions(&fakeHosts{local: "kaji-self", reply: func(string, any, any) error {
		sp.release(child.ID)
		<-told
		return errors.New("not connected")
	}})
	if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "second", SourceSessionID: lead.ID, NotifyOnFinish: true,
		Attachments: []protocol.SessionAttachment{{Type: protocol.AttachmentSessionRef, Path: protocol.SessionRef("kaji-other", "se-far")}}}); err != nil {
		t.Fatal(err)
	}
	<-told
	if rows := finishRows(t, mgr, lead.ID); len(rows) != 1 || strings.Contains(rows[0].Item.Detail.Output, "done: first") {
		t.Fatalf("the lead heard %+v about the work it gave", rows)
	}
}

func TestPermissionNoticeKeepsSubscription(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	parent, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{
		CallerSessionID: parent.ID,
		NotifyOnFinish:  true,
		Config:          protocol.SessionConfig{Provider: "scripted", Title: "Cleaner"},
		Prompt:          "needs-permission cleanup",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "permission notice", func() bool { return len(toolRows(t, mgr, parent.ID, "session_needs_permission")) == 1 })
	notice := toolRows(t, mgr, parent.ID, "session_needs_permission")[0].Item.Detail.Output
	if !strings.Contains(notice, "respond_to_permission") || !strings.Contains(notice, "rm -rf build") {
		t.Fatalf("permission notice lacks the request: %q", notice)
	}
	if len(mgr.FinishSubscriptions(parent.ID)) != 1 {
		t.Fatal("subscription should stay while the child waits on a permission")
	}
	perms := mgr.PendingPermissions()
	if len(perms) != 1 || perms[0].SessionID != child.ID {
		t.Fatalf("unexpected pending permissions: %+v", perms)
	}
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: child.ID, PermissionID: perms[0].Request.ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, child.ID)
	waitFor(t, "finish notice", func() bool { return len(toolRows(t, mgr, parent.ID, "session_finished")) == 1 })
	waitSettled(t, mgr, parent.ID)
}

func TestDeliverActiveTurnBehaviors(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	sender, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	target, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	sp.gate(target.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: target.ID, Text: "long task"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, target.ID)

	queued, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: target.ID, Text: "after you", SourceSessionID: sender.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !queued.Running || len(queued.Session.QueuedMessages) != 1 || !strings.Contains(queued.Guidance, "Queued") {
		t.Fatalf("queue receipt: %+v", queued)
	}
	if src := queued.Session.QueuedMessages[0].Source; src == nil || src.SessionID != sender.ID {
		t.Fatalf("queued message lost its source: %+v", queued.Session.QueuedMessages[0])
	}

	// The scripted provider cannot steer, so steer interrupts and the steered message runs first.
	steered, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: target.ID, Text: "urgent", SourceSessionID: sender.ID, ActiveTurnBehavior: protocol.ActiveTurnSteer})
	if err != nil {
		t.Fatal(err)
	}
	sp.release(target.ID)
	if !strings.Contains(steered.Guidance, "cannot steer") {
		t.Fatalf("steer guidance: %q", steered.Guidance)
	}
	// A drained queue can precede the next RunTurn call. Observe both follow-ups before checking the final state.
	waitStarted(t, sp, target.ID)
	waitStarted(t, sp, target.ID)
	waitSettled(t, mgr, target.ID)
	reqs := sp.requestsFor(target.ID)
	if len(reqs) != 3 {
		t.Fatalf("expected interrupted turn plus two follow-ups, got %d", len(reqs))
	}
	if !strings.HasPrefix(reqs[1].Prompt, "urgent\n\n<kaji-message kind=\"session-message\"") || !strings.HasPrefix(reqs[2].Prompt, "after you") {
		t.Fatalf("unexpected dispatch order: %q / %q", reqs[1].Prompt, reqs[2].Prompt)
	}
	if rows := toolRows(t, mgr, target.ID, "session_message"); len(rows) != 2 {
		t.Fatalf("session messages should render as session_message rows, got %d", len(rows))
	}

	if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: target.ID, Text: "x", ActiveTurnBehavior: "later"}); err == nil {
		t.Fatal("expected an error for an unknown behavior")
	}
	if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: target.ID, Text: "x", SourceSessionID: target.ID}); err == nil {
		t.Fatal("expected an error for a self message")
	}
}

func TestDirectReportSuppressesFinishNotice(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	parent, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: parent.ID, NotifyOnFinish: true, Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	sp.gate(child.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "work"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, child.ID)
	if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: parent.ID, Text: "here is my report", SourceSessionID: child.ID}); err != nil {
		t.Fatal(err)
	}
	sp.release(child.ID)
	waitSettled(t, mgr, child.ID)
	waitSettled(t, mgr, parent.ID)
	if rows := toolRows(t, mgr, parent.ID, "session_finished"); len(rows) != 0 {
		t.Fatalf("finish notice sent although the child already reported: %d", len(rows))
	}
	if rows := toolRows(t, mgr, parent.ID, "session_message"); len(rows) != 1 {
		t.Fatalf("expected the child's report, got %d", len(rows))
	}
}

func TestFollowLimitEndsSubscription(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	mgr.orch.followLimit = 20 * time.Millisecond
	parent, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Looper"}})
	if err != nil {
		t.Fatal(err)
	}
	mgr.SubscribeFinish(parent.ID, child.ID)
	mgr.startFollowing(mgr.FinishSubscriptions(parent.ID)[0])
	waitFor(t, "follow-limit notice", func() bool { return len(toolRows(t, mgr, parent.ID, "session_finished")) == 1 })
	if out := toolRows(t, mgr, parent.ID, "session_finished")[0].Item.Detail.Output; !strings.Contains(out, "stopped following") {
		t.Fatalf("follow-limit notice: %q", out)
	}
	waitFor(t, "the subscription to end at the follow limit", func() bool { return len(mgr.FinishSubscriptions(parent.ID)) == 0 })
	waitSettled(t, mgr, parent.ID)
}

func TestDeleteNotifiesCaller(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	parent, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: parent.ID, NotifyOnFinish: true, Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Delete(child.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "closed notice", func() bool { return len(toolRows(t, mgr, parent.ID, "session_closed")) == 1 })
	if len(mgr.FinishSubscriptions(parent.ID)) != 0 {
		t.Fatal("subscription should end when the child is deleted")
	}
	waitSettled(t, mgr, parent.ID)
}

func TestFormatSessionMessageMarker(t *testing.T) {
	got := formatSessionMessage("m-1", &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindMessage, SessionID: "se-1", Title: `A "quoted" <title>`}, "  héllo")
	want := "héllo\n\n<kaji-message kind=\"session-message\" message-id=\"m-1\" source-session-id=\"se-1\" source-session-title=\"A &quot;quoted&quot; &lt;title&gt;\" length=\"5\"/>"
	if got != want {
		t.Fatalf("marker mismatch\n got: %q\nwant: %q", got, want)
	}
}

func TestArchiveNotifiesCaller(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	parent, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: parent.ID, NotifyOnFinish: true, Config: protocol.SessionConfig{Provider: "scripted", Title: "Idle"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Archive(child.ID, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "closed notice", func() bool { return len(toolRows(t, mgr, parent.ID, "session_closed")) == 1 })
	if len(mgr.FinishSubscriptions(parent.ID)) != 0 {
		t.Fatal("subscription should end when the child is archived")
	}
	waitSettled(t, mgr, parent.ID)

	// A later turn of the unarchived child must not reach the former caller.
	if _, err := mgr.Archive(child.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "more"}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, child.ID)
	if got := len(sp.requestsFor(parent.ID)); got != 1 {
		t.Fatalf("caller should only run the closed notice turn, got %d", got)
	}
}

func TestUndeliveredMessageDropsSubscription(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	sender, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	target, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	mgr.mu.RLock()
	la := mgr.sessions[target.ID]
	mgr.mu.RUnlock()
	la.mu.Lock()
	la.snap.Status = protocol.SessionStatusClosed
	la.mu.Unlock()
	if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: target.ID, Text: "hello", SourceSessionID: sender.ID, NotifyOnFinish: true}); err == nil {
		t.Fatal("expected delivery to a closed session to fail")
	}
	if subs := mgr.FinishSubscriptions(sender.ID); len(subs) != 0 {
		t.Fatalf("an undelivered message should not leave a subscription: %+v", subs)
	}
}

func TestLastResponseAndActivityReadTheTimelineTail(t *testing.T) {
	mgr, _, st := newOrchestrationManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	// More rows than one forward page holds, so reading from the start would return stale entries.
	for i := 0; i < 1200; i++ {
		text := "old reply"
		if i == 1199 {
			text = "newest reply"
		}
		if _, err := st.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "reply", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if got := mgr.LastAssistantText(ag.ID); got != "newest reply" {
		t.Fatalf("last response = %q, want the newest reply", got)
	}
	act, err := mgr.Activity(ag.ID, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if act.UpdateCount != 3 || !strings.HasSuffix(act.Content, "newest reply") {
		t.Fatalf("activity does not end with the newest entry: %+v", act)
	}
}

func TestTaskRulesPersistAtLaunch(t *testing.T) {
	mgr, _, st := newOrchestrationManager(t)
	rules := []protocol.AppliedRule{{ID: "r", Scope: "project", Body: "old", Version: 1, Source: "B#3"}}
	a, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", SystemPrompt: "role", Rules: rules}})
	if err != nil {
		t.Fatal(err)
	}
	rules[0].Body = "new"
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	sp := newScriptedProvider()
	reg.Register(sp)
	restarted, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = restarted.SendMessage(protocol.SendSessionMessageRequest{SessionID: a.ID, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, restarted, a.ID)
	reqs := sp.requestsFor(a.ID)
	if len(reqs) != 1 || reqs[0].SystemPrompt != "role\n\n<kaji-rule id=\"r\" version=\"1\">\nold\n</kaji-rule>" || a.Rules[0].Body != "old" {
		t.Fatalf("wrong revision: %+v", reqs)
	}
}

// A stopped turn answers nothing, so the reply of an earlier turn must not be passed off as its own.
func TestWaitForFinishReportsAStoppedTurnWithoutAnOldReply(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	ag := runTurns(t, mgr, "scripted", "first")
	waitStarted(t, sp, ag.ID)
	res, err := mgr.WaitForFinish(t.Context(), ag.ID)
	if err != nil || res.LastMessage != "done: first" || res.Canceled {
		t.Fatalf("finished turn: %+v, %v", res, err)
	}
	sp.gate(ag.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "second"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, ag.ID)
	done := make(chan protocol.WaitForFinishResponse, 1)
	go func() {
		res, _ := mgr.WaitForFinish(context.Background(), ag.ID)
		done <- res
	}()
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	if res := <-done; !res.Canceled || res.LastMessage != "" {
		t.Fatalf("stopped turn: canceled %v, message %q", res.Canceled, res.LastMessage)
	}
}
