//go:build !js

package sessioncmd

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
		tw.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &row, Delta: delta})
	}
	send(asst, "Hel", "Hel")
	send(asst, "Hello", "lo")
	send(asst, "Hello", "") // finalize snapshot must not reprint
	send(protocol.TimelineRow{Sequence: 4, Retired: true, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage}}, "[Steer] taken back", "")
	tool := protocol.TimelineRow{Sequence: 6, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallRunning}}
	tw.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	tw.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	tool.Item.ToolStatus = protocol.ToolCallCompleted
	tw.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	tw.handle(protocol.SessionStreamEvent{Type: protocol.StreamPermissionRequested, Permission: &protocol.SessionPermissionRequest{ID: "perm-1", ToolName: "Edit"}})
	want := "Hello\n[Tool: Bash] running\n[Tool: Bash] completed\n[Permission Required] Edit (perm-1)\n"
	if buf.String() != want {
		t.Fatalf("got %q\nwant %q", buf.String(), want)
	}

	// The prompt comes again with its checkpoints when the turn ends; a compaction comes again because it is done.
	for _, jsonLines := range []bool{false, true} {
		var out bytes.Buffer
		w := newTimelineWriter(&out, "", jsonLines, true)
		prompt := protocol.TimelineRow{Sequence: 7, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Fix it", CheckpointRef: "a"}}
		w.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &prompt})
		ended := prompt
		ended.Item.EndCheckpointRef, ended.Item.TurnDiff = "b", &protocol.TurnDiffStat{}
		w.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &ended})
		if n := strings.Count(out.String(), "Fix it"); n != 1 {
			t.Fatalf("the prompt was printed %d times (json %v): %q", n, jsonLines, out.String())
		}
		compaction := protocol.TimelineRow{Sequence: 8, Item: protocol.TimelineItem{Type: protocol.TimelineCompaction, Streaming: true, Compaction: &protocol.CompactionDetail{}}}
		w.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &compaction})
		compaction.Item.Streaming = false
		w.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &compaction})
		if n := len(strings.Split(strings.TrimSpace(out.String()), "\n")); n != 3 {
			t.Fatalf("a compaction must be printed when it starts and ends (json %v): %q", jsonLines, out.String())
		}
	}

	var js bytes.Buffer
	jw := newTimelineWriter(&js, "text", true, false)
	row := asst
	row.Item.Text = "Hi"
	jw.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &row, Delta: "Hi"})
	jw.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	lines := strings.Split(strings.TrimSpace(js.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"text":"Hi"`) {
		t.Fatalf("ndjson = %q", js.String())
	}
}

// The events that arrived while the history was read are in the history already, and so are not printed again.
func TestTimelineWriterContinuesHistoryWithoutRepeatingIt(t *testing.T) {
	for _, jsonLines := range []bool{false, true} {
		var out bytes.Buffer
		tw := newTimelineWriter(&out, "", jsonLines, true)
		row := protocol.TimelineRow{Sequence: 5, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "one two"}}
		tw.writeHistory([]protocol.TimelineRow{row})
		out.Reset()
		for _, step := range [][2]string{{"one", "one"}, {"one two", " two"}, {"one two three", " two three"}, {"one two three four", " four"}} {
			row.Item.Text = step[0]
			tw.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &row, Delta: step[1]})
		}
		got := strings.NewReplacer(`{"type":"assistant_message","text":"`, "", `"}`, "", "\n", "").Replace(out.String())
		if got != " three four" {
			t.Errorf("json %v: after the history came %q", jsonLines, out.String())
		}
	}
}

func TestFilterSessionsScopesAndSorts(t *testing.T) {
	now := time.Now()
	list := []protocol.SessionSnapshot{
		{ID: "se-idle", Status: protocol.SessionStatusIdle, WorkspaceID: "ws-1", CreatedAt: now, Labels: map[string]string{"team": "core"}},
		{ID: "se-run", Status: protocol.SessionStatusRunning, WorkspaceID: "ws-1", CreatedAt: now.Add(-time.Hour), Labels: map[string]string{"team": "core"}},
		{ID: "se-arch", Status: protocol.SessionStatusIdle, WorkspaceID: "ws-1", Archived: true, CreatedAt: now},
		{ID: "se-old-ws", Status: protocol.SessionStatusIdle, WorkspaceID: "ws-gone", CreatedAt: now},
	}
	active := map[string]bool{"ws-1": true}
	got := filterSessions(list, active, sessionListOptions{}, nil)
	if len(got) != 2 || got[0].ID != "se-run" || got[1].ID != "se-idle" {
		t.Fatalf("default scope = %v", ids(got))
	}
	if got := filterSessions(list, active, sessionListOptions{global: true}, nil); len(got) != 3 {
		t.Fatalf("global = %v", ids(got))
	}
	if got := filterSessions(list, active, sessionListOptions{all: true}, nil); len(got) != 4 {
		t.Fatalf("all = %v", ids(got))
	}
	if got := filterSessions(list, active, sessionListOptions{all: true}, map[string]string{"team": "core"}); len(got) != 2 {
		t.Fatalf("labels = %v", ids(got))
	}
}

func ids(list []protocol.SessionSnapshot) []string {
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

func TestQueuedMessageIDFindsTheMessageThatWasSent(t *testing.T) {
	a := protocol.SessionSnapshot{QueuedMessages: []protocol.QueuedMessage{
		{ID: "q1", ClientMessageID: "m1", Text: "same"},
		{ID: "q2", ClientMessageID: "m2", Text: "other"},
	}}
	for id, want := range map[string]string{"m1": "q1", "m2": "q2", "m3": ""} {
		if got := queuedMessageID(a, id, "same"); got != want {
			t.Errorf("queuedMessageID(%s) = %q, want %q", id, got, want)
		}
	}
	// An older daemon does not name the client's ID on a steered message.
	a.QueuedMessages = append(a.QueuedMessages, protocol.QueuedMessage{ID: "q3", Text: "same "})
	if got := queuedMessageID(a, "m3", "same"); got != "q3" {
		t.Errorf("queuedMessageID without a client ID = %q", got)
	}
	// The daemon gives the first prompt of a keyed run an ID that the caller does not know.
	a.QueuedMessages = []protocol.QueuedMessage{{ID: "q4", ClientMessageID: "creation-1", Text: "first"}}
	if got := queuedMessageID(a, "", "first"); got != "q4" {
		t.Errorf("queuedMessageID of a keyed creation = %q", got)
	}
}

func TestFailureReason(t *testing.T) {
	failed := protocol.SessionSnapshot{Status: protocol.SessionStatusError, LastError: "not signed in\nrun\tlogin first"}
	if got := failureReason(failed); got != "not signed in run login first" {
		t.Fatalf("reason = %q", got)
	}
	failed.Status = protocol.SessionStatusRunning
	if got := failureReason(failed); got != "" {
		t.Fatalf("a running session shows the error %q", got)
	}
}
