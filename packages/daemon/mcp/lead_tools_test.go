//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func deferredConfig() protocol.DaemonConfig {
	return protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{
		"demo": {KajiTools: &protocol.KajiToolsPolicy{Mode: protocol.KajiToolsModeDeferred}},
	}}
}

func TestDeferredToolSearchLoadsGroups(t *testing.T) {
	srv, am, ops := newTestServer(t, deferredConfig())
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	names := srv.ToolNames(lead.ID)
	for _, want := range []string{"create_session", "send_session_message", "wait_for_session", "list_sessions", "get_session_activity", "list_session_queue", "tool_search", "tool_call"} {
		if !slices.Contains(names, want) {
			t.Fatalf("deferred session lacks core tool %s: %v", want, names)
		}
	}
	for _, gone := range []string{"create_terminal", "create_schedule", "browser_navigate", "list_workspaces"} {
		if slices.Contains(names, gone) {
			t.Fatalf("%s should be deferred: %v", gone, names)
		}
	}
	if ext := srv.ToolNames(""); slices.Contains(ext, "tool_search") || !slices.Contains(ext, "create_terminal") {
		t.Fatalf("external clients keep the full catalog: %v", ext)
	}

	ctx := context.Background()
	changed := make(chan struct{}, 4)
	st, ct := sdkmcp.NewInMemoryTransports()
	if _, err := srv.SessionServer(lead.ID).Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, &sdkmcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *sdkmcp.ToolListChangedRequest) {
			select {
			case changed <- struct{}{}:
			default:
			}
		},
	}).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })

	// A proxied call reaches a deferred tool before its group is loaded.
	var sc protocol.Schedule
	call(t, cs, "tool_call", map[string]any{"name": "create_schedule", "arguments": map[string]any{"cron": "0 9 * * 1", "prompt": "Summarize open PRs"}}, &sc)
	if sc.ID == "" || len(ops.schedules) != 1 || sc.WorkspaceID != "ws-1" {
		t.Fatalf("proxied schedule: %+v", sc)
	}
	res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "tool_call", Arguments: map[string]any{"name": "create_session"}})
	if err != nil || !res.IsError {
		t.Fatalf("tool_call must refuse listed tools: %v %+v", err, res)
	}
	// Arguments are held to the tool's schema as they are in a direct call.
	for name, args := range map[string]map[string]any{
		"missing argument":    {"cron": "0 9 * * 1"},
		"misspelled argument": {"cron": "0 9 * * 1", "prompt": "Summarize open PRs", "workspace": "ws-2"},
	} {
		res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "tool_call", Arguments: map[string]any{"name": "create_schedule", "arguments": args}})
		if err != nil || !res.IsError {
			t.Errorf("tool_call with a %s: err=%v, %+v, want a tool error", name, err, res)
		}
	}
	if len(ops.schedules) != 1 {
		t.Fatalf("a refused call created a schedule: %+v", ops.schedules)
	}

	var found struct {
		Tools []struct {
			Name        string `json:"name"`
			Group       string `json:"group"`
			InputSchema any    `json:"inputSchema"`
		} `json:"tools"`
		LoadedGroups   []string `json:"loadedGroups"`
		DeferredGroups []string `json:"deferredGroups"`
	}
	call(t, cs, "tool_search", map[string]any{"query": "capture terminal output"}, &found)
	if len(found.Tools) == 0 || found.Tools[0].Name != "capture_terminal" || found.Tools[0].InputSchema == nil {
		t.Fatalf("search ranking: %+v", found.Tools)
	}
	if !slices.Equal(found.LoadedGroups, []string{protocol.KajiToolGroupWorkspace}) || slices.Contains(found.DeferredGroups, protocol.KajiToolGroupWorkspace) {
		t.Fatalf("groups: loaded %v deferred %v", found.LoadedGroups, found.DeferredGroups)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no tools/list_changed after tool_search")
	}
	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(list.Tools, func(tl *sdkmcp.Tool) bool { return tl.Name == "create_terminal" }) {
		t.Fatal("loaded group is not listed")
	}
	var term protocol.TerminalInfo
	call(t, cs, "create_terminal", map[string]any{}, &term)
	if term.WorkspaceID != "ws-1" {
		t.Fatalf("loaded tool call: %+v", term)
	}
}

func TestScoreTool(t *testing.T) {
	d := deferredTool{group: protocol.KajiToolGroupSchedules, tool: &sdkmcp.Tool{Name: "create_schedule", Description: "Create a cron schedule that prompts a session"}}
	cases := map[string]int{
		"create_schedule": 100,
		"schedule":        3,
		"cron":            1,
		"cron session":    2,
		"weather":         0,
	}
	for q, want := range cases {
		if got := scoreTool(d, searchTerms(q)); got != want {
			t.Errorf("%q: got %d want %d", q, got, want)
		}
	}
	if got := scoreTool(d, searchTerms("schedules")); got != 3 {
		t.Errorf("a group name matches its tools: %d", got)
	}
}

func TestLeadToolsOverMCP(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, lead.ID)
	if slices.Contains(srv.ToolNames(lead.ID), "ask_parent") {
		t.Fatal("ask_parent is only for sessions with a parent")
	}

	var kids []sessionSummary
	for _, title := range []string{"One", "Two"} {
		var created sessionSummary
		call(t, cs, "create_session", map[string]any{"provider": "demo", "title": title, "notifyOnFinish": false}, &created)
		kids = append(kids, created)
	}
	if !slices.Contains(srv.ToolNames(kids[0].SessionID), "ask_parent") {
		t.Fatal("a child session should offer ask_parent")
	}

	var group struct {
		Address    string           `json:"address"`
		Recipients []map[string]any `json:"recipients"`
	}
	call(t, cs, "send_session_prompt", map[string]any{"sessionId": "@children", "prompt": "report status", "notifyOnFinish": false}, &group)
	if len(group.Recipients) != 2 || group.Recipients[0]["sessionId"] != kids[0].SessionID || group.Recipients[1]["sessionId"] != kids[1].SessionID {
		t.Fatalf("group send: %+v", group)
	}
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "send_session_message", Arguments: map[string]any{"session_id": "@codex", "text": "x"}})
	if err != nil || !res.IsError {
		t.Fatalf("an empty group must fail: %v %+v", err, res)
	}
	for _, k := range kids {
		waitSettled(t, am, k.SessionID)
	}

	var view struct {
		SessionID string `json:"sessionId"`
		Length    int    `json:"length"`
		Messages  []any  `json:"messages"`
	}
	call(t, cs, "list_session_queue", map[string]any{"sessionId": kids[0].SessionID}, &view)
	if view.SessionID != kids[0].SessionID || view.Length != 0 || view.Messages == nil {
		t.Fatalf("queue view: %+v", view)
	}
	res, err = cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "update_queued_message", Arguments: map[string]any{"sessionId": kids[0].SessionID, "messageId": "q-gone", "text": "x"}})
	if err != nil || !res.IsError {
		t.Fatalf("stale edit should fail: %v %+v", err, res)
	}
	var stale struct {
		Error string `json:"error"`
		Queue struct {
			SessionID string `json:"sessionId"`
		} `json:"queue"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].(*sdkmcp.TextContent).Text), &stale); err != nil || stale.Error != "QUEUE_CHANGED" || stale.Queue.SessionID != kids[0].SessionID {
		t.Fatalf("QUEUE_CHANGED payload: %v %+v", err, stale)
	}

	// The child asks, the lead replies through its own session.
	child := connect(t, srv, kids[0].SessionID)
	var asked struct {
		QuestionID string `json:"questionId"`
	}
	call(t, child, "ask_parent", map[string]any{"question": "Which branch?"}, &asked)
	var status struct {
		Session sessionSummary `json:"session"`
	}
	call(t, cs, "get_session_status", map[string]any{"sessionId": kids[0].SessionID}, &status)
	if asked.QuestionID == "" || status.Session.AwaitingQuestionID != asked.QuestionID {
		t.Fatalf("awaiting state: %q %+v", asked.QuestionID, status.Session)
	}
	// The demo provider answers a prompt mentioning a question with a question of its own, so the lead stays busy; reply does not need it idle.
	call(t, cs, "reply", map[string]any{"questionId": asked.QuestionID, "answer": "main"}, nil)
	status.Session = sessionSummary{}
	call(t, cs, "get_session_status", map[string]any{"sessionId": kids[0].SessionID}, &status)
	if status.Session.AwaitingQuestionID != "" {
		t.Fatalf("answered question still awaited: %+v", status.Session)
	}
	waitSettled(t, am, kids[0].SessionID)
	if err := am.Abort(lead.ID); err != nil {
		t.Fatal(err)
	}
}

func TestCheckArgumentsTakesWhatADirectCallTakes(t *testing.T) {
	type input struct {
		ID    string   `json:"id"`
		Limit int      `json:"limit,omitempty"`
		Names []string `json:"names,omitempty"`
		Wait  *bool    `json:"wait,omitempty"`
	}
	for args, ok := range map[string]bool{
		`{"id":"a"}`: true,
		`{"id":"a","limit":5,"names":["x"],"wait":true}`: true,
		`{"id":"a","names":null,"wait":null}`:            true,
		`{"id":"a","limit":1.5}`:                         false,
		`{"id":"a","limit":"5"}`:                         false,
		`{"limit":5}`:                                    false,
		`{"id":"a","extra":1}`:                           false,
		`[]`:                                             false,
	} {
		if err := checkArguments[input](json.RawMessage(args)); (err == nil) != ok {
			t.Errorf("%s: err = %v, want accepted=%v", args, err, ok)
		}
	}
}
