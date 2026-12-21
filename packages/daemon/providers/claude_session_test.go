//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type recordingReporter struct {
	mu         sync.Mutex
	background [][]BackgroundWorkInput
	subagents  []SubagentEvent
}

func (r *recordingReporter) OnBackgroundWork(items []BackgroundWorkInput) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.background = append(r.background, append([]BackgroundWorkInput(nil), items...))
}

func (r *recordingReporter) OnSubagent(ev SubagentEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.subagents = append(r.subagents, ev)
}

func (r *recordingReporter) lastBackground() []BackgroundWorkInput {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.background) == 0 {
		return nil
	}
	return r.background[len(r.background)-1]
}

func (r *recordingReporter) snapshotSubagents() []SubagentEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]SubagentEvent(nil), r.subagents...)
}

// TestClaudeSessionHelper emulates an interactive stream-json Claude process that stays alive across turns.
func TestClaudeSessionHelper(t *testing.T) {
	if os.Getenv("KAJI_CLAUDE_SESSION_HELPER") != "1" {
		return
	}
	runFakeClaudeSession()
	os.Exit(0)
}

func writeClaudeSessionWrapper(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "fake-claude-session.sh")
	body := fmt.Sprintf("#!/bin/sh\nexport KAJI_CLAUDE_SESSION_HELPER=1\nexec %q -test.run=TestClaudeSessionHelper -- \"$@\"\n", exe)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func runFakeClaudeSession() {
	enc := json.NewEncoder(os.Stdout)
	var mu sync.Mutex
	emit := func(v map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		v["session_id"] = "sess-live"
		_ = enc.Encode(v)
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	turn := 0
	for sc.Scan() {
		var msg map[string]any
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		switch msg["type"] {
		case "control_request":
			req, _ := msg["request"].(map[string]any)
			emit(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": msg["request_id"]}})
			if req["subtype"] == "interrupt" {
				emit(map[string]any{"type": "result", "subtype": "error_during_execution"})
			}
			if req["subtype"] == "stop_task" {
				emit(map[string]any{"type": "system", "subtype": "task_notification", "task_id": req["task_id"], "status": "killed"})
				emit(map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": []any{}})
			}
		case "user":
			turn++
			emit(map[string]any{"type": "system", "subtype": "init"})
			if m, _ := msg["message"].(map[string]any); m["content"] == "hang" {
				// Keep working until interrupted.
				emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": "working"}}}})
				continue
			}
			if turn == 1 {
				emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_use", "id": "toolu_task", "name": "Task", "input": map[string]any{"description": "Map the repo", "subagent_type": "Explore", "prompt": "look around"}},
				}}})
				emit(map[string]any{"type": "system", "subtype": "task_started", "task_id": "agent-task", "tool_use_id": "toolu_task", "task_type": "local_agent", "subagent_type": "Explore", "description": "Map the repo"})
				emit(map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_task", "message": map[string]any{"id": "m-child", "content": []any{
					map[string]any{"type": "tool_use", "id": "toolu_child_ls", "name": "Bash", "input": map[string]any{"command": "ls"}},
				}}})
				emit(map[string]any{"type": "user", "parent_tool_use_id": "toolu_task", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "toolu_child_ls", "content": "main.go"},
				}}})
				emit(map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_task", "message": map[string]any{"id": "m-child2", "content": []any{
					map[string]any{"type": "text", "text": "child report"},
				}}})
				emit(map[string]any{"type": "system", "subtype": "task_notification", "task_id": "agent-task", "tool_use_id": "toolu_task", "status": "completed"})
				emit(map[string]any{"type": "user", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "toolu_task", "content": "child report"},
				}}})
				emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_use", "id": "toolu_bg", "name": "Bash", "input": map[string]any{"command": "sleep 100", "description": "Long sleep", "run_in_background": true}},
				}}})
				emit(map[string]any{"type": "system", "subtype": "task_started", "task_id": "bash-1", "tool_use_id": "toolu_bg", "task_type": "local_bash", "is_backgrounded": true})
				emit(map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": []any{
					map[string]any{"task_id": "bash-1", "task_type": "local_bash"},
					map[string]any{"task_id": "agent-x", "task_type": "local_agent"},
				}})
			}
			emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "text", "text": fmt.Sprintf("turn %d pid %d", turn, os.Getpid())},
			}}})
			emit(map[string]any{"type": "result", "subtype": "success", "total_cost_usd": 0.01, "usage": map[string]any{"input_tokens": 10, "output_tokens": 2}})
		}
	}
}

func TestClaudeSessionPersistsAcrossTurnsWithBackgroundWorkAndSubagents(t *testing.T) {
	bin := writeClaudeSessionWrapper(t)
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	t.Cleanup(func() { cl.CloseSession("ag-1") })
	reporter := &recordingReporter{}
	allow := func(context.Context, protocol.AgentPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionAllowOnce, nil
	}
	req := TurnRequest{AgentID: "ag-1", Cwd: t.TempDir(), Prompt: "first", AskPermission: allow, Background: reporter}

	sink1 := newRecordingSink()
	res1, err := cl.RunTurn(context.Background(), req, sink1)
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if res1.Persistence == nil || res1.Persistence.SessionID != "sess-live" {
		t.Fatalf("turn 1 persistence: %+v", res1.Persistence)
	}
	if !strings.HasPrefix(res1.LastText, "turn 1 pid ") {
		t.Fatalf("turn 1 text: %q", res1.LastText)
	}
	if sink1.tools["toolu_task"] != protocol.ToolCallCompleted || sink1.tools["toolu_bg"] != protocol.ToolCallRunning {
		t.Fatalf("parent tool cards: %+v", sink1.tools)
	}
	if _, leaked := sink1.tools["toolu_child_ls"]; leaked {
		t.Fatal("a subagent's tool call leaked into the parent timeline")
	}

	bg := reporter.lastBackground()
	if len(bg) != 1 || bg[0].ID != "bash-1" || bg[0].Kind != protocol.BackgroundWorkKindShell || !bg[0].CanStop || bg[0].Command != "sleep 100" || bg[0].Description != "Long sleep" {
		t.Fatalf("background inventory must list the shell with its command and skip subagent tasks: %+v", bg)
	}

	var status protocol.ProviderSubagentStatus
	var childItems []*protocol.TimelineItem
	for _, ev := range reporter.snapshotSubagents() {
		if ev.ID != "toolu_task" {
			t.Fatalf("unexpected subagent id %q", ev.ID)
		}
		if ev.Type == SubagentUpsert && ev.Status != "" {
			status = ev.Status
		}
		if ev.Type == SubagentUpsert && ev.Title != "" && ev.Title != "Explore" {
			t.Fatalf("subagent title %q", ev.Title)
		}
		if ev.Type == SubagentTimeline {
			childItems = append(childItems, ev.Item)
		}
	}
	if status != protocol.ProviderSubagentCompleted {
		t.Fatalf("task_notification must complete the subagent, got %q", status)
	}
	if len(childItems) != 3 || childItems[0].ToolStatus != protocol.ToolCallRunning || childItems[1].ID != "toolu_child_ls" || childItems[1].ToolStatus != protocol.ToolCallCompleted || childItems[1].Detail.Command != "ls" || childItems[2].Text != "child report" {
		t.Fatalf("child timeline: %+v", childItems)
	}

	// The second turn reuses the same process: the background shell is still alive.
	req.Prompt = "second"
	req.Resume = res1.Persistence
	res2, err := cl.RunTurn(context.Background(), req, newRecordingSink())
	if err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	pid1 := strings.TrimPrefix(res1.LastText, "turn 1 pid ")
	if res2.LastText != "turn 2 pid "+pid1 {
		t.Fatalf("second turn must run on the same process: %q vs pid %s", res2.LastText, pid1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.StopBackgroundWork(ctx, "ag-1", "bash-1"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if bg := reporter.lastBackground(); len(bg) != 0 {
		t.Fatalf("stopped shell still listed: %+v", bg)
	}
	if err := cl.StopBackgroundWork(ctx, "ag-1", "bash-1"); err == nil {
		t.Fatal("stopping work that is gone must fail")
	}

	// A different model needs a new process.
	req.Model = "claude-haiku-4-5"
	res3, err := cl.RunTurn(context.Background(), req, newRecordingSink())
	if err != nil {
		t.Fatalf("turn 3: %v", err)
	}
	if strings.HasSuffix(res3.LastText, "pid "+pid1) {
		t.Fatalf("a changed model must start a new process: %q", res3.LastText)
	}
}

func TestClaudeNormalizeTaskToolIsSubagent(t *testing.T) {
	d := normalizeToolDetail("Task", map[string]any{"description": "Map", "prompt": "go"})
	if d.Type != protocol.ToolDetailSubAgent || d.Description != "Map" {
		t.Fatalf("unexpected detail %+v", d)
	}
	if mapClaudeTaskStatus("killed") != protocol.ProviderSubagentCanceled || mapClaudeTaskStatus("paused") != protocol.ProviderSubagentRunning || mapClaudeTaskStatus("weird") != "" {
		t.Fatal("task status mapping")
	}
}

func TestOpenCodeChildTrackerRoutesChildSessions(t *testing.T) {
	rep := &recordingReporter{}
	tr := newOpenCodeChildTracker("root", "/w", rep)
	if tr.handle("message.part.updated", map[string]any{"part": map[string]any{"sessionID": "root", "id": "p", "type": "text", "text": "hi"}}) {
		t.Fatal("root session events must not be consumed")
	}
	if !tr.handle("session.created", map[string]any{"info": map[string]any{"id": "child", "parentID": "root", "title": "Find tests"}}) {
		t.Fatal("child session creation must be consumed")
	}
	if !tr.handle("message.part.updated", map[string]any{"part": map[string]any{"sessionID": "child", "id": "p1", "type": "tool", "tool": "grep", "callID": "c1", "state": map[string]any{"status": "completed", "input": map[string]any{"pattern": "Test"}, "output": "x_test.go"}}}) {
		t.Fatal("child part must be consumed")
	}
	tr.handle("session.idle", map[string]any{"sessionID": "child"})
	evs := rep.snapshotSubagents()
	if len(evs) != 3 || evs[0].Title != "Find tests" || evs[1].Item.ToolStatus != protocol.ToolCallCompleted || evs[1].Item.Detail.Output != "x_test.go" || evs[2].Status != protocol.ProviderSubagentCompleted {
		t.Fatalf("unexpected child events %+v", evs)
	}
	detail := &protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent}
	tr.linkTaskTool("call-task", map[string]any{"metadata": map[string]any{"sessionId": "child"}}, detail)
	if detail.SubAgentID != "child" {
		t.Fatalf("task tool not linked: %+v", detail)
	}
}

func TestClaudeSessionInterruptKeepsProcess(t *testing.T) {
	bin := writeClaudeSessionWrapper(t)
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	t.Cleanup(func() { cl.CloseSession("ag-int") })
	allow := func(context.Context, protocol.AgentPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionAllowOnce, nil
	}
	req := TurnRequest{AgentID: "ag-int", Cwd: t.TempDir(), Prompt: "hang", AskPermission: allow, Background: &recordingReporter{}}
	ctx, cancel := context.WithCancel(context.Background())
	sink := newRecordingSink()
	go func() {
		for {
			sink.mu.Lock()
			started := sink.assistant != ""
			sink.mu.Unlock()
			if started {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	res, err := cl.RunTurn(ctx, req, sink)
	if err != context.Canceled {
		t.Fatalf("an aborted turn must report cancellation, got %v", err)
	}
	cl.sessions.mu.Lock()
	sess := cl.sessions.byAgent["ag-int"]
	cl.sessions.mu.Unlock()
	if sess == nil {
		t.Fatal("an interrupted turn must keep the Claude process alive")
	}
	req.Prompt = "next"
	req.Resume = res.Persistence
	res2, err := cl.RunTurn(context.Background(), req, newRecordingSink())
	if err != nil || !strings.HasPrefix(res2.LastText, "turn 2 pid ") {
		t.Fatalf("turn after interrupt: %q %v", res2.LastText, err)
	}
}

func TestClaudeSessionTurnOnExitedProcessIsRefusedAndRetried(t *testing.T) {
	bin := writeClaudeSessionWrapper(t)
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	t.Cleanup(func() { cl.CloseSession("ag-gone") })
	allow := func(context.Context, protocol.AgentPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionAllowOnce, nil
	}
	req := TurnRequest{AgentID: "ag-gone", Cwd: t.TempDir(), Prompt: "first", AskPermission: allow, Background: &recordingReporter{}}
	sess, err := cl.acquireSession(bin, nil, req)
	if err != nil {
		t.Fatal(err)
	}
	// The process exits after the turn acquired the session but before the turn starts on it.
	sess.close()
	select {
	case <-sess.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("closed session did not exit")
	}
	done := make(chan error, 1)
	go func() {
		_, err := sess.runTurn(context.Background(), req, newRecordingSink())
		done <- err
	}()
	select {
	case err := <-done:
		if err != errClaudeSessionGone {
			t.Fatalf("a turn on an exited session must be refused, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a turn on an exited session hung")
	}

	// An idle release racing a new turn: the released session refuses it and RunTurn starts a fresh process.
	res, err := cl.RunTurn(context.Background(), req, newRecordingSink())
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	cl.sessions.mu.Lock()
	live := cl.sessions.byAgent["ag-gone"]
	cl.sessions.mu.Unlock()
	// The fake harness leaves a background shell from turn 1; pretend it finished so the session is idle.
	live.mu.Lock()
	live.liveTasks = nil
	live.mu.Unlock()
	live.idleCheck()
	req.Resume = res.Persistence
	req.Prompt = "after idle"
	res2, err := cl.RunTurn(context.Background(), req, newRecordingSink())
	if err != nil || !strings.HasPrefix(res2.LastText, "turn 1 pid ") {
		t.Fatalf("turn after idle release must run on a new process: %q %v", res2.LastText, err)
	}
	if res2.LastText == res.LastText {
		t.Fatalf("idle release must drop the old process: %q", res2.LastText)
	}
}

func TestOpenCodeChildTrackerSettlesRunningChildrenAtTurnEnd(t *testing.T) {
	rep := &recordingReporter{}
	tr := newOpenCodeChildTracker("root", "/w", rep)
	tr.handle("session.created", map[string]any{"info": map[string]any{"id": "child", "parentID": "root"}})
	tr.handle("session.created", map[string]any{"info": map[string]any{"id": "done", "parentID": "root"}})
	tr.handle("session.idle", map[string]any{"sessionID": "done"})
	tr.settleRunning(protocol.ProviderSubagentCompleted)
	if tr.status["child"] != protocol.ProviderSubagentCompleted || tr.status["done"] != protocol.ProviderSubagentCompleted {
		t.Fatalf("running children must settle when the parent turn ends: %+v", tr.status)
	}
	n := len(rep.snapshotSubagents())
	tr.settleRunning(protocol.ProviderSubagentFailed)
	if len(rep.snapshotSubagents()) != n {
		t.Fatal("settled children must not be reported again")
	}
}
