//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/profiles"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeOps records daemon operations for tool tests.
type fakeOps struct {
	schedules []protocol.Schedule
	written   []string
	notified  []string
	snoozes   []protocol.WorkspaceSnoozeRequest
	mutes     []protocol.WorkspaceMuteRequest
	labels    []protocol.WorkspaceLabelsEditRequest
	statuses  []protocol.WorkspaceStatusRequest
	created   []protocol.CreateWorkspaceRequest
	scripts   []protocol.ScriptStatus
	scriptErr error
	stopped   []string
}

func (f *fakeOps) CreateWorkspace(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	f.created = append(f.created, req)
	return protocol.CreateWorkspaceResponse{Workspace: protocol.Workspace{ID: "ws-new", Cwd: req.Cwd, Title: req.Title}}, nil
}
func (f *fakeOps) RenameWorkspace(id, title string) (protocol.Workspace, error) {
	return protocol.Workspace{ID: id, Title: title}, nil
}
func (f *fakeOps) RegenerateWorkspaceTitle(ctx context.Context, id string, force bool) (protocol.Workspace, error) {
	return protocol.Workspace{ID: id, Title: "Generated title", TitleSource: protocol.TitleSourceAuto}, nil
}
func (f *fakeOps) ArchiveWorkspace(ctx context.Context, id string, removeWorktree bool) (protocol.Workspace, error) {
	return protocol.Workspace{ID: id, Archived: true}, nil
}
func (f *fakeOps) SetWorkspaceSnooze(req protocol.WorkspaceSnoozeRequest) (protocol.Workspace, error) {
	f.snoozes = append(f.snoozes, req)
	return protocol.Workspace{ID: req.WorkspaceID, SnoozedUntil: req.Until}, nil
}
func (f *fakeOps) SetWorkspaceStatus(req protocol.WorkspaceStatusRequest) (protocol.Workspace, error) {
	f.statuses = append(f.statuses, req)
	ws := protocol.Workspace{ID: req.WorkspaceID}
	if req.Comment != nil {
		ws.Comment = *req.Comment
	}
	if req.BoardStatus != nil {
		ws.BoardStatus = *req.BoardStatus
	}
	return ws, nil
}
func (f *fakeOps) SetWorkspaceMute(req protocol.WorkspaceMuteRequest) (protocol.Workspace, error) {
	f.mutes = append(f.mutes, req)
	return protocol.Workspace{ID: req.WorkspaceID, Muted: req.Muted, MutedUntil: req.Until}, nil
}
func (f *fakeOps) EditWorkspaceLabels(req protocol.WorkspaceLabelsEditRequest) (protocol.WorkspaceLabelsEditResponse, error) {
	f.labels = append(f.labels, req)
	return protocol.WorkspaceLabelsEditResponse{Workspace: protocol.Workspace{ID: req.WorkspaceID}, Labels: req.Add}, nil
}
func (f *fakeOps) ListTerminals(string) []protocol.TerminalInfo { return nil }
func (f *fakeOps) CreateTerminal(req protocol.CreateTerminalRequest) (protocol.TerminalInfo, error) {
	return protocol.TerminalInfo{ID: "term-1", WorkspaceID: req.WorkspaceID, Cwd: req.Cwd}, nil
}
func (f *fakeOps) KillTerminal(string) error { return nil }
func (f *fakeOps) CaptureTerminal(string) (string, error) {
	return "\x1b[32mok\x1b[0m\r\nline two\r\n", nil
}
func (f *fakeOps) WriteTerminal(id string, data []byte) error {
	f.written = append(f.written, string(data))
	return nil
}
func (f *fakeOps) ListScripts(string, string) ([]protocol.ScriptStatus, error) {
	return f.scripts, f.scriptErr
}
func (f *fakeOps) StartScript(string, string, string) (protocol.ScriptStatus, error) {
	return protocol.ScriptStatus{}, nil
}
func (f *fakeOps) StopScript(_, _, scriptID string) error {
	f.stopped = append(f.stopped, scriptID)
	return nil
}
func (f *fakeOps) ListSchedules() ([]protocol.Schedule, error) {
	return f.schedules, nil
}
func (f *fakeOps) CreateSchedule(sc protocol.Schedule) (protocol.Schedule, error) {
	sc.ID = "sched-1"
	f.schedules = append(f.schedules, sc)
	return sc, nil
}
func (f *fakeOps) UpdateSchedule(sc protocol.Schedule) (protocol.Schedule, error) {
	for i := range f.schedules {
		if f.schedules[i].ID == sc.ID {
			f.schedules[i] = sc
		}
	}
	return sc, nil
}
func (f *fakeOps) DeleteSchedule(string) error { return nil }
func (f *fakeOps) ScheduleLogs(string, int) ([]protocol.ScheduleRun, error) {
	return nil, nil
}
func (f *fakeOps) RunScheduleOnce(id string) (protocol.ScheduleRun, error) {
	return protocol.ScheduleRun{ScheduleID: id}, nil
}
func (f *fakeOps) ScheduleWebhookEndpoint(id string) (protocol.WebhookEndpoint, bool, error) {
	for _, sc := range f.schedules {
		if sc.ID == id && sc.Webhook != nil {
			return protocol.WebhookEndpoint{ID: sc.Webhook.EndpointID, TargetKind: protocol.WebhookTargetSchedule, TargetID: id, Preset: sc.Webhook.Preset, Path: protocol.WebhookPathPrefix + sc.Webhook.EndpointID}, true, nil
		}
	}
	return protocol.WebhookEndpoint{}, false, nil
}
func (f *fakeOps) NotifyScheduleRun(sessionID, message string) (protocol.ScheduleRun, error) {
	f.notified = append(f.notified, sessionID+": "+message)
	return protocol.ScheduleRun{ID: "run-1", ScheduleID: "sched-1", Notified: true}, nil
}
func (f *fakeOps) ProviderSnapshots(context.Context) []protocol.ProviderSnapshotEntry {
	return []protocol.ProviderSnapshotEntry{{Provider: "demo", Label: "Demo", Status: protocol.ProviderStatusReady, Enabled: true, Models: []protocol.AgentModelDefinition{{ID: "kaji-fast"}}}}
}

func newTestServer(t *testing.T, cfg protocol.DaemonConfig) (*Server, *session.Manager, *fakeOps) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mock := providers.NewMockProvider()
	mock.StepDelay = 0
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(mock)
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	ops := &fakeOps{}
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{
		Ops:      ops,
		Config:   func() protocol.DaemonConfig { return cfg },
		Profiles: profiles.NewManager(st),
	})
	return srv, am, ops
}

func connect(t *testing.T, srv *Server, callerID string) *sdkmcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := sdkmcp.NewInMemoryTransports()
	if _, err := srv.SessionServer(callerID).Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *sdkmcp.ClientSession, name string, args map[string]any, out any) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*sdkmcp.TextContent).Text
	if res.IsError {
		t.Fatalf("%s failed: %s", name, text)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			t.Fatalf("%s: %v in %s", name, err, text)
		}
	}
}

func waitSettled(t *testing.T, am *session.Manager, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		snap, _ := am.Get(id)
		if snap.Status != protocol.SessionStatusRunning && len(snap.QueuedMessages) == 0 {
			return
		}
		if _, err := am.WaitForFinish(ctx, id); err != nil || ctx.Err() != nil {
			t.Fatalf("session %s did not settle", id)
		}
	}
}

func TestToolCatalogPolicies(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	all := srv.ToolNames("")
	for _, want := range []string{"create_session", "send_session_prompt", "get_session_status", "get_session_activity", "kill_session", "respond_to_permission", "create_workspace", "capture_terminal", "send_terminal_keys", "list_models", "create_schedule", "pause_schedule", "browser_navigate"} {
		if !slices.Contains(all, want) {
			t.Fatalf("catalog lacks %s: %v", want, all)
		}
	}

	caller, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	off := false
	srv.deps.Config = func() protocol.DaemonConfig {
		return protocol.DaemonConfig{
			DisabledKajiToolGroups: []string{protocol.KajiToolGroupSchedules, protocol.KajiToolGroupBrowser},
			Providers: map[string]protocol.ProviderUserConf{
				"demo":  {KajiTools: &protocol.KajiToolsPolicy{DisabledTools: []string{"kill_session"}}},
				"codex": {KajiTools: &protocol.KajiToolsPolicy{Enabled: &off}},
			},
		}
	}
	limited := srv.ToolNames(caller.ID)
	for _, gone := range []string{"kill_session", "create_schedule", "browser_navigate"} {
		if slices.Contains(limited, gone) {
			t.Fatalf("%s should be filtered: %v", gone, limited)
		}
	}
	if !slices.Contains(limited, "create_session") {
		t.Fatalf("policy removed too much: %v", limited)
	}
	if ext := srv.ToolNames(""); slices.Contains(ext, "create_schedule") || !slices.Contains(ext, "kill_session") {
		t.Fatalf("external clients follow groups only: %v", ext)
	}
}

func TestCallerScopedSessionTools(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Model: "kaji-deep", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, lead.ID)

	var created sessionSummary
	call(t, cs, "create_session", map[string]any{"provider": "demo/kaji-fast", "initialPrompt": "write a haiku", "title": "Poet"}, &created)
	if created.ParentSessionID != lead.ID || created.WorkspaceID != "ws-1" || created.Cwd != dir || created.Model != "kaji-fast" {
		t.Fatalf("subagent not scoped to caller: %+v", created)
	}
	// The caller hears of the subagent's end. The subscription itself cannot be looked at, since the short first turn may have used it up already.
	told := func() bool {
		tl, err := am.FetchTimeline(protocol.FetchTimelineRequest{SessionID: lead.ID, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(tl.Rows, func(r protocol.TimelineRow) bool {
			return r.Item.ToolName == "session_finished" && r.Item.Detail.Description == "Poet"
		})
	}
	for deadline := time.Now().Add(10 * time.Second); !told(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the caller was not told that the subagent finished")
		}
	}
	var same sessionSummary
	call(t, cs, "create_session", map[string]any{"title": "Same", "notifyOnFinish": false}, &same)
	if same.Provider != "demo" || same.Model != "kaji-deep" {
		t.Fatalf("a subagent without a provider does not run its caller's: %+v", same)
	}
	if msg := callErr(t, connect(t, srv, ""), "create_session", map[string]any{"cwd": dir}); !strings.Contains(msg, "no provider given") {
		t.Fatalf("a client without a provider: %s", msg)
	}
	waitSettled(t, am, created.SessionID)
	waitSettled(t, am, lead.ID)

	var receipt map[string]any
	call(t, cs, "send_session_prompt", map[string]any{"sessionId": created.SessionID, "prompt": "another one", "notifyOnFinish": false}, &receipt)
	if !strings.Contains(receipt["guidance"].(string), "idle") {
		t.Fatalf("unexpected guidance: %v", receipt)
	}
	waitSettled(t, am, created.SessionID)

	var status struct {
		Session     sessionSummary `json:"session"`
		LastMessage string         `json:"lastMessage"`
	}
	call(t, cs, "get_session_status", map[string]any{"sessionId": created.SessionID}, &status)
	if status.Session.SessionID != created.SessionID || status.LastMessage == "" {
		t.Fatalf("status: %+v", status)
	}

	var activity session.SessionActivity
	call(t, cs, "get_session_activity", map[string]any{"sessionId": created.SessionID, "limit": 3}, &activity)
	if activity.UpdateCount == 0 || activity.UpdateCount > 3 || activity.Content == "" {
		t.Fatalf("activity: %+v", activity)
	}

	var mode map[string]any
	call(t, cs, "set_session_mode", map[string]any{"sessionId": created.SessionID, "modeId": "plan"}, &mode)
	if mode["newMode"] != "plan" {
		t.Fatalf("mode: %v", mode)
	}

	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "kill_session", Arguments: map[string]any{"sessionId": lead.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("a session must not be able to kill itself")
	}
	call(t, cs, "kill_session", map[string]any{"sessionId": created.SessionID}, nil)
	if _, ok := am.Get(created.SessionID); ok {
		t.Fatal("killed session still exists")
	}
	waitSettled(t, am, lead.ID)
}

func TestWorkspaceTerminalAndScheduleTools(t *testing.T) {
	srv, am, ops := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, lead.ID)

	var term protocol.TerminalInfo
	call(t, cs, "create_terminal", map[string]any{}, &term)
	if term.WorkspaceID != "ws-1" || term.Cwd != dir {
		t.Fatalf("terminal not placed in caller workspace: %+v", term)
	}
	call(t, cs, "send_terminal_keys", map[string]any{"terminalId": "term-1", "keys": "C-c"}, nil)
	call(t, cs, "send_terminal_keys", map[string]any{"terminalId": "term-1", "keys": "Enter", "literal": true}, nil)
	if len(ops.written) != 2 || ops.written[0] != "\x03" || ops.written[1] != "Enter" {
		t.Fatalf("terminal input: %q", ops.written)
	}
	var capture struct {
		Lines      []string `json:"lines"`
		TotalLines int      `json:"totalLines"`
	}
	call(t, cs, "capture_terminal", map[string]any{"terminalId": "term-1"}, &capture)
	if capture.TotalLines != 2 || capture.Lines[0] != "ok" {
		t.Fatalf("capture: %+v", capture)
	}

	var sc protocol.Schedule
	call(t, cs, "create_schedule", map[string]any{"cron": "0 9 * * 1", "prompt": "Summarize open PRs"}, &sc)
	if sc.Provider != "demo" || sc.WorkspaceID != "ws-1" || sc.Cwd != dir || sc.Name != "Summarize open PRs" {
		t.Fatalf("schedule defaults: %+v", sc)
	}
	call(t, cs, "pause_schedule", map[string]any{"id": sc.ID}, &sc)
	if !sc.Paused || !ops.schedules[0].Paused {
		t.Fatalf("pause: %+v", sc)
	}

	var models map[string]any
	call(t, cs, "list_models", map[string]any{"provider": "demo"}, &models)
	if models["provider"] != "demo" {
		t.Fatalf("models: %v", models)
	}
}

func TestEncodeKeyToken(t *testing.T) {
	cases := map[string]string{
		"Enter":    "\r",
		"C-c":      "\x03",
		"S-Tab":    "\x1b[Z",
		"Up":       "\x1b[A",
		"C-M-Left": "\x1b[1;7D",
		"F1":       "\x1bOP",
		"F5":       "\x1b[15~",
		"PageDown": "\x1b[6~",
		"M-x":      "\x1bx",
		"BSpace":   "\x7f",
		"ls -la":   "ls -la",
	}
	for in, want := range cases {
		if got := encodeKeyToken(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestCaptureLinesRange(t *testing.T) {
	raw := "a\nb\nc\nd\n"
	start, end := -2, -1
	lines, total := captureLines(raw, &start, &end, false, true)
	if total != 4 || len(lines) != 1 || lines[0] != "c" {
		t.Fatalf("range: %v %d", lines, total)
	}
	lines, _ = captureLines(raw, nil, nil, true, true)
	if len(lines) != 4 {
		t.Fatalf("scrollback: %v", lines)
	}
}
