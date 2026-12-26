//go:build !js

package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// lateToolProvider starts a command, waits, and passes on another word about it once its turn is over.
type lateToolProvider struct {
	*stallProvider
	sinks chan providers.EventSink
}

func (p lateToolProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if !strings.Contains(req.Prompt, "work") {
		return p.stallProvider.RunTurn(ctx, req, sink)
	}
	sink.OnAssistantDelta("Looking.")
	sink.OnToolCallStart("call-1", "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "tail -f build.log"})
	p.sinks <- sink
	if strings.Contains(req.Prompt, "fail") {
		return providers.TurnResult{}, errors.New("the harness went away")
	}
	<-ctx.Done()
	return providers.TurnResult{}, ctx.Err()
}

func interruptedRows(rows []protocol.TimelineRow) []protocol.TimelineRow {
	var out []protocol.TimelineRow
	for _, r := range rows {
		if r.Item.Type == protocol.TimelineTurnInterrupted {
			out = append(out, r)
		}
	}
	return out
}

func TestTurnCutShortSettlesItsRows(t *testing.T) {
	for _, tc := range []struct {
		name, prompt string
		end          func(t *testing.T, mgr *Manager, sessionID string)
		row          bool
	}{
		{"stopped by the user", "work", func(t *testing.T, mgr *Manager, sessionID string) {
			if err := mgr.Abort(sessionID); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"interrupted for a queued message", "work", func(t *testing.T, mgr *Manager, sessionID string) {
			snap, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: "next"})
			if err != nil || len(snap.QueuedMessages) != 1 {
				t.Fatalf("queue %d, %v", len(snap.QueuedMessages), err)
			}
			if _, err := mgr.PromoteQueuedMessageNow(sessionID, snap.QueuedMessages[0].ID); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"failed", "work and fail", func(*testing.T, *Manager, string) {}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := lateToolProvider{newStallProvider(false), make(chan providers.EventSink, 1)}
			mgr, _ := newRewindTestManager(t, prov)
			ag := createStallSession(t, mgr)
			send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: tc.prompt})
			sink := <-prov.sinks
			tc.end(t, mgr, ag.ID)
			waitTurnFinished(t, mgr, ag.ID)
			requireToolsSettled(t, mgr, ag.ID)

			// The harness can still report on the command, start another and say something.
			sink.OnToolCallUpdate("call-1", protocol.ToolCallRunning, nil)
			sink.OnToolCallStart("call-2", "Bash", nil)
			sink.OnAssistantDelta("One more thing.")
			requireToolsSettled(t, mgr, ag.ID)
			rows := activeRows(t, mgr, ag.ID)
			for _, r := range rows {
				if r.Item.Streaming {
					t.Fatalf("%q still streams", r.Item.Text)
				}
			}

			got := interruptedRows(rows)
			if !tc.row {
				if len(got) != 0 {
					t.Fatalf("got %+v, want no row", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("got %d rows, want 1", len(got))
			}
			if it := got[0].Item; it.Interrupted != protocol.TurnInterruptedStopped || it.Text != "Stopped after 1s" || it.TurnID == "" {
				t.Fatalf("row = %+v", it)
			}
		})
	}
}

// cutAgent saves an agent as a daemon leaves it that goes away in the middle of a turn: a command runs, a reply arrives, and a question waits. The turn's rows are a minute apart from its start.
func cutAgent(t *testing.T, st *store.Store, labels map[string]string) protocol.SessionSnapshot {
	t.Helper()
	started := time.Now().Add(-time.Minute).UTC()
	snap, err := st.SaveSession(protocol.SessionSnapshot{
		ID: "ag-1", WorkspaceID: "ws-1", Cwd: t.TempDir(), Provider: "demo", Labels: labels,
		Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", TurnStartedAt: &started,
		PendingQuestions:  []protocol.SessionQuestionRequest{{ID: "q-1", SessionID: "ag-1", Title: "Which one?"}},
		AttentionRequired: true, AttentionReason: "question:q-1", AttentionTimestamp: &started,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, Text: "long work"},
		{Type: protocol.TimelineToolCall, CallID: "c1", ToolName: "Bash", ToolStatus: protocol.ToolCallRunning},
		{Type: protocol.TimelineToolCall, CallID: "c2", ToolName: "Bash", ToolStatus: protocol.ToolCallWaiting},
		{Type: protocol.TimelineAssistantMessage, Text: "I am", Streaming: true},
	} {
		it.TurnID = "turn-1"
		if _, err := st.AppendTimelineRow(snap.ID, snap.Epoch, it); err != nil {
			t.Fatal(err)
		}
	}
	return snap
}

func TestCrashSettlesTheTurnItCut(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ag := cutAgent(t, st, nil)
	for _, start := range []string{"the first start", "the second start"} {
		mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
		if err != nil {
			t.Fatal(err)
		}
		snap, _ := mgr.Get(ag.ID)
		if snap.Status != protocol.SessionStatusIdle || protocol.SessionNeedsInput(snap) || !snap.AttentionRequired || snap.AttentionReason != protocol.AttentionError {
			t.Fatalf("%s: status %s, questions %d, attention %v %q", start, snap.Status, len(snap.PendingQuestions), snap.AttentionRequired, snap.AttentionReason)
		}
		rows := activeRows(t, mgr, ag.ID)
		for _, r := range rows {
			if r.Item.Streaming || unfinishedTool(r.Item.ToolStatus) {
				t.Fatalf("%s: row %d still runs", start, r.Sequence)
			}
		}
		got := interruptedRows(rows)
		if len(got) != 1 || got[0].Sequence != rows[len(rows)-1].Sequence || got[0].Sequence != snap.LastSequence {
			t.Fatalf("%s: %d rows say the turn was cut, want one at the end", start, len(got))
		}
		if it := got[0].Item; it.Interrupted != protocol.TurnInterruptedDaemonExit || it.TurnDurationMs < 59_000 || it.TurnDurationMs > 70_000 {
			t.Fatalf("%s: row = %+v", start, it)
		}
	}
}

// A turn that is reported or continued some other way gets no row or no attention of its own.
func TestCrashStaysQuietWhereSomethingElseTells(t *testing.T) {
	for _, tc := range []struct {
		name      string
		labels    map[string]string
		rows      int
		attention bool
	}{
		{"the daemon continues it", map[string]string{resumeOnStartupLabel: "true"}, 0, false},
		{"studio starts it again", map[string]string{"kaji.bot_role": "studio"}, 0, false},
		{"its scheduled run is recorded as interrupted", map[string]string{protocol.LabelScheduleRun: "run-1"}, 1, false},
		{"its scheduled run was over", map[string]string{protocol.LabelScheduleRun: "run-0"}, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := store.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			if _, err := st.SaveSchedule(protocol.Schedule{ID: "s"}); err != nil {
				t.Fatal(err)
			}
			for id, status := range map[string]string{"run-0": protocol.ScheduleRunCompleted, "run-1": protocol.ScheduleRunRunning} {
				if err := st.SaveScheduleRun(protocol.ScheduleRun{ID: id, ScheduleID: "s", Status: status}); err != nil {
					t.Fatal(err)
				}
			}
			ag := cutAgent(t, st, tc.labels)
			mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
			if err != nil {
				t.Fatal(err)
			}
			snap, _ := mgr.Get(ag.ID)
			if cut := mgr.TakeCutTurns(); len(cut) != tc.rows || len(mgr.TakeCutTurns()) != 0 {
				t.Fatalf("%d turns are over", len(cut))
			}
			rows := activeRows(t, mgr, ag.ID)
			if n := len(interruptedRows(rows)); n != tc.rows || snap.AttentionRequired != tc.attention || protocol.SessionNeedsInput(snap) {
				t.Fatalf("%d rows, attention %v %q", n, snap.AttentionRequired, snap.AttentionReason)
			}
			if unfinishedTool(rows[1].Item.ToolStatus) {
				t.Fatal("the command still runs")
			}
			act, err := mgr.ReadActivity(context.Background(), protocol.SessionActivityRequest{SessionID: ag.ID}, false)
			if err != nil {
				t.Fatal(err)
			}
			if told := strings.Contains(act.Content, "[Interrupted] Kaji quit unexpectedly"); told != (tc.rows > 0) {
				t.Fatalf("an agent that reads this one is told: %v\n%s", told, act.Content)
			}
		})
	}
}

// A turn that goes on in a worker is left as it is.
func TestSurvivingTurnIsNotSettled(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ag := cutAgent(t, st, nil)
	host := survivingTurn{turnID: "turn-1", end: make(chan struct{})}
	mgr, err := NewManager(st, providers.NewRegistryWithSessions(protocol.DaemonConfig{}, "", host))
	if err != nil {
		t.Fatal(err)
	}
	snap, _ := mgr.Get(ag.ID)
	rows := activeRows(t, mgr, ag.ID)
	if snap.Status != protocol.SessionStatusRunning || len(interruptedRows(rows)) != 0 || rows[1].Item.ToolStatus != protocol.ToolCallRunning || !rows[3].Item.Streaming {
		t.Fatalf("status %s, rows %+v", snap.Status, rows)
	}
}
