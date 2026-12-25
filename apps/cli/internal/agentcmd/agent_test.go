//go:build !js

package agentcmd

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestParseFlags(t *testing.T) {
	kv, err := parseKeyValues("--label", []string{"a=1,b=2", "c="})
	if err != nil || kv["a"] != "1" || kv["b"] != "2" || kv["c"] != "" || len(kv) != 3 {
		t.Fatalf("labels = %v %v", kv, err)
	}
	if _, err := parseKeyValues("--label", []string{"novalue"}); err == nil {
		t.Fatal("expected key=value error")
	}
	env, err := parseEnvFlags([]string{"LIST=a,b", "EMPTY="})
	if err != nil || env["LIST"] != "a,b" || env["EMPTY"] != "" {
		t.Fatalf("env = %v %v", env, err)
	}
	for in, want := range map[string]time.Duration{"30": 30 * time.Second, "5m": 5 * time.Minute, "1.5": 1500 * time.Millisecond} {
		if got, err := cmdutil.ParseDurationFlag("--timeout", in); err != nil || got != want {
			t.Fatalf("parseDurationFlag(%q) = %v %v", in, got, err)
		}
	}
	if _, err := cmdutil.ParseDurationFlag("--timeout", "-1"); err == nil {
		t.Fatal("expected error for negative duration")
	}
}

func TestSelectRowsAndFilters(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rows := []protocol.TimelineRow{
		{Sequence: 1, Timestamp: base, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "hi"}},
		{Sequence: 2, Timestamp: base.Add(time.Minute), Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash"}},
		{Sequence: 3, Timestamp: base.Add(2 * time.Minute), Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "done"}},
		{Sequence: 4, Timestamp: base.Add(3 * time.Minute), Item: protocol.TimelineItem{Type: protocol.TimelineError, Text: "boom"}},
	}
	if got := selectRows(rows, time.Time{}, "tools", -1); len(got) != 1 || got[0].Sequence != 2 {
		t.Fatalf("tools filter = %v", got)
	}
	if got := selectRows(rows, time.Time{}, "text", 1); len(got) != 1 || got[0].Sequence != 3 {
		t.Fatalf("text tail = %v", got)
	}
	if got := selectRows(rows, base.Add(90*time.Second), "", -1); len(got) != 2 {
		t.Fatalf("since = %v", got)
	}
	if got := selectRows(rows, time.Time{}, "errors", 0); len(got) != 0 {
		t.Fatalf("tail 0 = %v", got)
	}
}

func TestTimelineWriterStreamsWithoutDuplicates(t *testing.T) {
	var buf bytes.Buffer
	tw := newTimelineWriter(&buf, "", false, true)
	asst := protocol.TimelineRow{Sequence: 5, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage}}
	send := func(row protocol.TimelineRow, text, delta string) {
		row.Item.Text = text
		tw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &row, Delta: delta})
	}
	send(asst, "Hel", "Hel")
	send(asst, "Hello", "lo")
	send(asst, "Hello", "") // finalize snapshot must not reprint
	send(protocol.TimelineRow{Sequence: 4, Retired: true, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage}}, "[Steer] taken back", "")
	tool := protocol.TimelineRow{Sequence: 6, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallRunning}}
	tw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	tw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	tool.Item.ToolStatus = protocol.ToolCallCompleted
	tw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	tw.handle(protocol.AgentStreamEvent{Type: protocol.StreamPermissionRequested, Permission: &protocol.AgentPermissionRequest{ID: "perm-1", ToolName: "Edit"}})
	want := "Hello\n[Tool: Bash] running\n[Tool: Bash] completed\n[Permission Required] Edit (perm-1)\n"
	if buf.String() != want {
		t.Fatalf("got %q\nwant %q", buf.String(), want)
	}

	// The prompt comes again with its checkpoints when the turn ends; a compaction comes again because it is done.
	for _, jsonLines := range []bool{false, true} {
		var out bytes.Buffer
		w := newTimelineWriter(&out, "", jsonLines, true)
		prompt := protocol.TimelineRow{Sequence: 7, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Fix it", CheckpointRef: "a"}}
		w.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &prompt})
		ended := prompt
		ended.Item.EndCheckpointRef, ended.Item.TurnDiff = "b", &protocol.TurnDiffStat{}
		w.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &ended})
		if n := strings.Count(out.String(), "Fix it"); n != 1 {
			t.Fatalf("the prompt was printed %d times (json %v): %q", n, jsonLines, out.String())
		}
		compaction := protocol.TimelineRow{Sequence: 8, Item: protocol.TimelineItem{Type: protocol.TimelineCompaction, Streaming: true, Compaction: &protocol.CompactionDetail{}}}
		w.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &compaction})
		compaction.Item.Streaming = false
		w.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &compaction})
		if n := len(strings.Split(strings.TrimSpace(out.String()), "\n")); n != 3 {
			t.Fatalf("a compaction must be printed when it starts and ends (json %v): %q", jsonLines, out.String())
		}
	}

	var js bytes.Buffer
	jw := newTimelineWriter(&js, "text", true, false)
	row := asst
	row.Item.Text = "Hi"
	jw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &row, Delta: "Hi"})
	jw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	lines := strings.Split(strings.TrimSpace(js.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"text":"Hi"`) {
		t.Fatalf("ndjson = %q", js.String())
	}
}

func TestFilterAgentsScopesAndSorts(t *testing.T) {
	now := time.Now()
	list := []protocol.AgentSnapshot{
		{ID: "ag-idle", Status: protocol.AgentStatusIdle, WorkspaceID: "ws-1", CreatedAt: now, Labels: map[string]string{"team": "core"}},
		{ID: "ag-run", Status: protocol.AgentStatusRunning, WorkspaceID: "ws-1", CreatedAt: now.Add(-time.Hour), Labels: map[string]string{"team": "core"}},
		{ID: "ag-arch", Status: protocol.AgentStatusIdle, WorkspaceID: "ws-1", Archived: true, CreatedAt: now},
		{ID: "ag-old-ws", Status: protocol.AgentStatusIdle, WorkspaceID: "ws-gone", CreatedAt: now},
	}
	active := map[string]bool{"ws-1": true}
	got := filterAgents(list, active, agentListOptions{}, nil)
	if len(got) != 2 || got[0].ID != "ag-run" || got[1].ID != "ag-idle" {
		t.Fatalf("default scope = %v", ids(got))
	}
	if got := filterAgents(list, active, agentListOptions{global: true}, nil); len(got) != 3 {
		t.Fatalf("global = %v", ids(got))
	}
	if got := filterAgents(list, active, agentListOptions{all: true}, nil); len(got) != 4 {
		t.Fatalf("all = %v", ids(got))
	}
	if got := filterAgents(list, active, agentListOptions{all: true}, map[string]string{"team": "core"}); len(got) != 2 {
		t.Fatalf("labels = %v", ids(got))
	}
}

func ids(list []protocol.AgentSnapshot) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.ID
	}
	return out
}

func TestIsSameOrDescendant(t *testing.T) {
	for _, c := range []struct {
		root, path string
		want       bool
	}{
		{"/src/app", "/src/app/", true},
		{"/src/app", "/src/app/sub", true},
		{"/src/app", "/src/application", false},
		// A connected host may run Windows whatever this computer runs.
		{`C:\src\app`, `C:\src\app\sub`, true},
		{`C:\src\app`, `C:\src\application`, false},
	} {
		if got := isSameOrDescendant(c.root, c.path); got != c.want {
			t.Errorf("isSameOrDescendant(%q, %q) = %v", c.root, c.path, got)
		}
	}
}

func TestFailureReason(t *testing.T) {
	failed := protocol.AgentSnapshot{Status: protocol.AgentStatusError, LastError: "not signed in\nrun\tlogin first"}
	if got := failureReason(failed); got != "not signed in run login first" {
		t.Fatalf("reason = %q", got)
	}
	failed.Status = protocol.AgentStatusRunning
	if got := failureReason(failed); got != "" {
		t.Fatalf("a running agent shows the error %q", got)
	}
}

func TestAgentTableSaysWhatAgentsDo(t *testing.T) {
	doing := func(k protocol.AgentDoingKind, detail string) *protocol.AgentDoing {
		return &protocol.AgentDoing{Kind: k, Detail: detail}
	}
	agents := []protocol.AgentSnapshot{
		{ID: "a", Status: protocol.AgentStatusRunning, Doing: doing(protocol.DoingTesting, "go test ./...")},
		{ID: "b", Status: protocol.AgentStatusRunning, Doing: doing(protocol.DoingCoding, "main.go"), PendingPermissions: []protocol.AgentPermissionRequest{{ID: "p"}}},
		{ID: "c", Status: protocol.AgentStatusRunning},
		{ID: "d", Status: protocol.AgentStatusIdle},
	}
	headers, rows := agentTable(agents, false)
	if headers[2] != "DOING" {
		t.Fatalf("headers = %v", headers)
	}
	for i, want := range []string{"running tests", "waiting", "working", "idle"} {
		if rows[i][2] != want {
			t.Errorf("agent %s is %q, want %q", rows[i][0], rows[i][2], want)
		}
	}
	if got := doingLabel(agents[0], true); got != "running tests: go test ./..." {
		t.Errorf("in detail the agent is %q", got)
	}
	if got := doingLabel(agents[1], true); got != "waiting" {
		t.Errorf("an agent that asks first is %q", got)
	}

	var screen strings.Builder
	drawAgents(&screen, agents, false, 3)
	if lines := strings.Split(screen.String(), "\r\n"); len(lines) != 3 || !strings.Contains(lines[2], "… 3 more") {
		t.Errorf("on three lines the list is %q", screen.String())
	}
}
