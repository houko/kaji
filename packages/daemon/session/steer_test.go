//go:build !js

package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// steerableProvider is a scriptedProvider that says it takes messages into a running turn but never reads them; the first take messages come back in the turn's result.
type steerableProvider struct {
	*scriptedProvider
	take int
}

func (p *steerableProvider) ID() string             { return "steerable" }
func (p *steerableProvider) SupportsSteering() bool { return true }

func (p *steerableProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	var res providers.TurnResult
	_, err := p.scriptedProvider.RunTurn(ctx, req, sink)
	for range min(p.take, len(req.SteerCh)) {
		res.Undelivered = append(res.Undelivered, <-req.SteerCh)
	}
	return res, err
}

// startGated creates a session of provider and starts a turn on it that runs until the provider releases it.
func startGated(t *testing.T, mgr *Manager, sp *scriptedProvider, provider string) string {
	t.Helper()
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: provider}})
	if err != nil {
		t.Fatal(err)
	}
	sp.gate(ag.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "task"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, ag.ID)
	return ag.ID
}

// waitStopped waits for the running turn to end, whatever is left in the queue.
func waitStopped(t *testing.T, mgr *Manager, id string) protocol.SessionSnapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := mgr.WaitForFinish(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return res.Session
}

func queuedTexts(a protocol.SessionSnapshot) []string {
	var out []string
	for _, q := range a.QueuedMessages {
		out = append(out, q.Text)
	}
	return out
}

func userTexts(t *testing.T, mgr *Manager, id string) []string {
	t.Helper()
	page, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: id})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range page.Rows {
		if r.Item.Type == protocol.TimelineUserMessage {
			out = append(out, r.Item.Text)
		}
	}
	return out
}

func TestSteerWaitsFirstInLineWhenTheTurnCannotTakeIt(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	id := startGated(t, mgr, sp, "scripted")
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "later"}); err != nil {
		t.Fatal(err)
	}
	snap, err := mgr.Steer(protocol.SteerSessionRequest{SessionID: id, Text: "now"})
	if err != nil {
		t.Fatal(err)
	}
	if got := queuedTexts(snap); !slices.Equal(got, []string{"now", "later"}) {
		t.Fatalf("queue after the steer: %q", got)
	}
	if got := userTexts(t, mgr, id); !slices.Equal(got, []string{"task"}) {
		t.Fatalf("a message nobody took must not show as delivered: %q", got)
	}
	sp.release(id)
	waitStarted(t, sp, id)
	waitStarted(t, sp, id)
	waitSettled(t, mgr, id)
	if got := userTexts(t, mgr, id); !slices.Equal(got, []string{"task", "now", "later"}) {
		t.Fatalf("messages sent: %q", got)
	}
}

func TestSteersTheTurnNeverReadAreSentAfterIt(t *testing.T) {
	// The provider hands back the first messages itself, and the rest stay in the channel or did not fit into it.
	for _, take := range []int{0, 3} {
		t.Run(fmt.Sprintf("take=%d", take), func(t *testing.T) {
			mgr, sp, _ := newOrchestrationManager(t)
			mgr.getRegistry().Register(&steerableProvider{scriptedProvider: sp, take: take})
			id := startGated(t, mgr, sp, "steerable")
			want := []string{"task"}
			for i := range 9 {
				text := fmt.Sprintf("steer %d", i)
				want = append(want, text)
				if _, err := mgr.Steer(protocol.SteerSessionRequest{SessionID: id, Text: text}); err != nil {
					t.Fatal(err)
				}
			}
			snap, _ := mgr.Get(id)
			if got := queuedTexts(snap); !slices.Equal(got, []string{"steer 8"}) {
				t.Fatalf("only the message that does not fit waits: %q", got)
			}
			if got := userTexts(t, mgr, id); len(got) != 9 || got[8] != "[Steer] steer 7" {
				t.Fatalf("messages handed to the turn: %q", got)
			}
			sp.release(id)
			for range 9 {
				waitStarted(t, sp, id)
			}
			waitSettled(t, mgr, id)
			if got := userTexts(t, mgr, id); !slices.Equal(got, want) {
				t.Fatalf("each message must be sent once, in order: %q", got)
			}
		})
	}
}

func TestStoppedTurnKeepsItsUnreadSteersQueued(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.getRegistry().Register(&steerableProvider{scriptedProvider: sp})
	id := startGated(t, mgr, sp, "steerable")
	if _, err := mgr.Steer(protocol.SteerSessionRequest{SessionID: id, Text: "now"}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Abort(id); err != nil {
		t.Fatal(err)
	}
	snap := waitStopped(t, mgr, id)
	if got := queuedTexts(snap); !slices.Equal(got, []string{"now"}) {
		t.Fatalf("queue after the stop: %q", got)
	}
	if got := userTexts(t, mgr, id); !slices.Equal(got, []string{"task"}) {
		t.Fatalf("messages after the stop: %q", got)
	}
}

// A client that was away when a message was taken back holds its row and learns from the next page that it is gone, also when no newer row follows.
func TestCatchUpNamesASteerTakenBack(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.getRegistry().Register(&steerableProvider{scriptedProvider: sp})
	id := startGated(t, mgr, sp, "steerable")
	held, err := mgr.Steer(protocol.SteerSessionRequest{SessionID: id, Text: "now"})
	if err != nil {
		t.Fatal(err)
	}
	cursor := protocol.TimelineCursor{Epoch: held.Epoch, Seq: held.LastSequence}
	if fresh, _ := mgr.TimelineFreshness(id, cursor); fresh != protocol.TimelineCurrent {
		t.Fatalf("before the turn ended the cursor is %s", fresh)
	}
	if err := mgr.Abort(id); err != nil {
		t.Fatal(err)
	}
	waitStopped(t, mgr, id)
	for _, seq := range []int64{cursor.Seq, cursor.Seq + 10} {
		at := protocol.TimelineCursor{Epoch: cursor.Epoch, Seq: seq}
		if fresh, _ := mgr.TimelineFreshness(id, at); fresh != protocol.TimelineBehind {
			t.Fatalf("a client at %d was told it is %s", seq, fresh)
		}
		page, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: id, Direction: protocol.TimelineDirectionAfter, Cursor: &at})
		if err != nil {
			t.Fatal(err)
		}
		if page.Reset || !slices.Equal(page.RetiredSequences, []int64{cursor.Seq}) {
			t.Fatalf("page after %d: reset %v, retired %v, want %d", seq, page.Reset, page.RetiredSequences, cursor.Seq)
		}
	}
}

func TestUnreadSteerOfAnotherSessionKeepsItsSender(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.getRegistry().Register(&steerableProvider{scriptedProvider: sp, take: 1})
	lead, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	id := startGated(t, mgr, sp, "steerable")
	if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: id, Text: "now", SourceSessionID: lead.ID, ActiveTurnBehavior: protocol.ActiveTurnSteer}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Abort(id); err != nil {
		t.Fatal(err)
	}
	snap := waitStopped(t, mgr, id)
	if len(snap.QueuedMessages) != 1 || snap.QueuedMessages[0].Text != "now" || snap.QueuedMessages[0].Source == nil || snap.QueuedMessages[0].Source.SessionID != lead.ID {
		t.Fatalf("queue after the stop: %+v", snap.QueuedMessages)
	}
	if rows := toolRows(t, mgr, id, "session_message"); len(rows) != 0 {
		t.Fatalf("the undelivered message still shows as delivered: %+v", rows)
	}
}

// The daemon restarts while the turn has not read two messages: one of another session, too long for its row, and one of a session without a title.
func TestUnreadSteersOfOtherSessionsKeepTheirSenderAfterARestart(t *testing.T) {
	long := strings.Repeat("word ", protocol.TimelineToolCallBudget/4) + "end"
	sent := []protocol.QueuedMessage{
		{Text: long, Source: &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindMessage, SessionID: "se-lead", Title: `Lead "one" <a>`}},
		{Text: "quote\n\n<kaji-message message-id=\"steer-0\"/>", Source: &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindMessage, SessionID: "se-other"}},
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	snap, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Cwd: t.TempDir(), Provider: "steerable", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1"})
	if err != nil {
		t.Fatal(err)
	}
	host := survivingTurn{turnID: "turn-1", end: make(chan struct{}), err: context.Canceled}
	for i, m := range sent {
		item := sourcedMessageItem(protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: fmt.Sprintf("steer-%d", i), TurnID: "turn-1", Text: m.Text}, m.Source)
		if _, err := st.AppendTimelineRow(snap.ID, snap.Epoch, item); err != nil {
			t.Fatal(err)
		}
		host.res.Undelivered = append(host.res.Undelivered, formatSessionMessage(item.ID, m.Source, m.Text))
	}
	reg := providers.NewRegistryWithSessions(protocol.DaemonConfig{}, "", host)
	reg.Register(&steerableProvider{scriptedProvider: newScriptedProvider()})
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	mgr.ReattachSessions()
	close(host.end)
	got := waitStopped(t, mgr, snap.ID).QueuedMessages
	if len(got) != len(sent) {
		t.Fatalf("queued %d messages, want %d", len(got), len(sent))
	}
	for i, m := range got {
		if m.Text != sent[i].Text {
			t.Errorf("message %d has %d characters ending in %q, want %d", i, len(m.Text), m.Text[max(0, len(m.Text)-80):], len(sent[i].Text))
		}
		if m.Source == nil || *m.Source != *sent[i].Source {
			t.Errorf("message %d is from %+v, want %+v", i, m.Source, sent[i].Source)
		}
	}
	if rows := toolRows(t, mgr, snap.ID, "session_message"); len(rows) != 0 {
		t.Errorf("%d undelivered messages still show as delivered", len(rows))
	}
}

func TestSteerWaitsBehindACompaction(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	id := startGated(t, mgr, sp, "scripted")
	la, _ := mgr.lookup(id)
	la.mu.Lock()
	la.snap.QueuedMessages = []protocol.QueuedMessage{compactionQueued(id, protocol.CompactionOverflow, ""), {ID: "q-later", Text: "later"}}
	la.mu.Unlock()
	snap, err := mgr.Steer(protocol.SteerSessionRequest{SessionID: id, Text: "now"})
	if err != nil {
		t.Fatal(err)
	}
	if got := queuedTexts(snap); len(got) != 3 || !isCompactionSource(snap.QueuedMessages[0].Source) || strings.Join(got[1:], " ") != "now later" {
		t.Fatalf("queue after the steer: %q", got)
	}
}

// The turn ends while the steered message is still on its way to the clients.
func TestClientsGetASteeredRowBeforeItIsTakenBack(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.getRegistry().Register(&steerableProvider{scriptedProvider: sp})
	id := startGated(t, mgr, sp, "steerable")
	var (
		mu      sync.Mutex
		retired []bool
	)
	takenBack := make(chan struct{})
	ended := sync.OnceFunc(func() {
		sp.release(id)
		select {
		case <-takenBack:
		case <-time.After(200 * time.Millisecond):
		}
	})
	t.Cleanup(mgr.Subscribe("steer-order", Listener{
		OnSessionUpdate: func(a protocol.SessionSnapshot) {
			if a.ID == id && a.Status == protocol.SessionStatusRunning && len(a.QueuedMessages) == 0 {
				ended()
			}
		},
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			if ev.Row == nil || !isSteerRow(ev.Row.Item) {
				return
			}
			mu.Lock()
			retired = append(retired, ev.Row.Retired)
			mu.Unlock()
			if ev.Row.Retired {
				close(takenBack)
			}
		},
	}))
	if _, err := mgr.Steer(protocol.SteerSessionRequest{SessionID: id, Text: "now"}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, id)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(retired, []bool{false, true}) {
		t.Fatalf("the steered row was sent as retired = %v", retired)
	}
}

// A message sent again with its ID, as after a lost connection, must not steer or interrupt a second time.
func TestSteerAndInterruptDeliverAMessageIDOnce(t *testing.T) {
	for behavior, want := range map[string][]string{
		protocol.ActiveTurnSteer:     {"task", "[Steer] now"},
		protocol.ActiveTurnInterrupt: {"task", "now"},
	} {
		t.Run(behavior, func(t *testing.T) {
			mgr, sp, _ := newOrchestrationManager(t)
			mgr.getRegistry().Register(&steerableProvider{scriptedProvider: sp})
			id := startGated(t, mgr, sp, "steerable")
			req := protocol.SendSessionMessageRequest{SessionID: id, Text: "now", ClientMessageID: "cm-1", ActiveTurnBehavior: behavior}
			snap, err := mgr.SendMessage(req)
			if err != nil {
				t.Fatal(err)
			}
			if behavior == protocol.ActiveTurnInterrupt {
				if q := snap.QueuedMessages; len(q) != 1 || q[0].ClientMessageID != "cm-1" {
					t.Fatalf("queue = %+v, want the message with its ID", q)
				}
				waitStarted(t, sp, id)
				// The row follows the start of the turn's status, so wait for both.
				waitFor(t, "the interrupting message to run", func() bool { return len(userTexts(t, mgr, id)) == 2 })
			}
			if _, err := mgr.SendMessage(req); err != nil {
				t.Fatal(err)
			}
			if snap, _ := mgr.Get(id); snap.Status != protocol.SessionStatusRunning || len(snap.QueuedMessages) != 0 {
				t.Fatalf("sending it again left the session %s with %q queued", snap.Status, queuedTexts(snap))
			}
			if got := userTexts(t, mgr, id); !slices.Equal(got, want) {
				t.Fatalf("messages = %q, want %q", got, want)
			}
			conflict := req
			conflict.Text = "something else"
			if _, err := mgr.SendMessage(conflict); !errors.Is(err, ErrRequestKeyConflict) {
				t.Fatalf("other text with the same ID: %v", err)
			}
			sp.release(id)
			waitSettled(t, mgr, id)
		})
	}
}

// A running turn takes text only, so a picture sent into it must wait with its message instead of being dropped.
func TestSteerWithAttachmentsWaitsForTheNextTurn(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.getRegistry().Register(&steerableProvider{scriptedProvider: sp})
	id := startGated(t, mgr, sp, "steerable")
	stall := 7
	picture := protocol.SessionAttachment{Type: "image", Name: "shot.png", MimeType: "image/png", Data: "aGk="}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "later"}); err != nil {
		t.Fatal(err)
	}
	snap, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Attachments: []protocol.SessionAttachment{picture}, ClientMessageID: "cm-2", ActiveTurnBehavior: protocol.ActiveTurnSteer, TurnStallMinutes: &stall})
	if err != nil {
		t.Fatal(err)
	}
	q := snap.QueuedMessages
	if len(q) != 2 || q[1].Text != "later" || q[0].ClientMessageID != "cm-2" || len(q[0].Attachments) != 1 || q[0].Attachments[0].Name != "shot.png" || q[0].TurnStallMinutes == nil || *q[0].TurnStallMinutes != stall {
		t.Fatalf("queue = %+v", q)
	}
	sp.release(id)
	waitSettled(t, mgr, id)
	if reqs := sp.requestsFor(id); len(reqs) != 3 || len(reqs[1].Attachments) != 1 {
		t.Fatalf("turns = %+v", reqs)
	}
	if _, err := mgr.Steer(protocol.SteerSessionRequest{SessionID: id, Text: " "}); err == nil {
		t.Fatal("a steer with neither text nor attachments must be refused")
	}
}

func TestRewindingFilesToASteeredMessageIsRefused(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.getRegistry().Register(&steerableProvider{scriptedProvider: sp})
	id := startGated(t, mgr, sp, "steerable")
	if _, err := mgr.Steer(protocol.SteerSessionRequest{SessionID: id, Text: "now"}); err != nil {
		t.Fatal(err)
	}
	rows := activeRows(t, mgr, id)
	task, steer := userRow(t, rows, "task"), userRow(t, rows, "[Steer] now")
	for _, mode := range []string{"files", "both"} {
		_, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: id, ToSequence: steer.Sequence, Mode: mode})
		if err == nil || !strings.Contains(err.Error(), "start of a turn") || !strings.Contains(err.Error(), fmt.Sprintf("position %d,", task.Sequence)) {
			t.Fatalf("rewinding %s to a steered message: %v", mode, err)
		}
	}
	if snap, _ := mgr.Get(id); snap.Status != protocol.SessionStatusRunning {
		t.Fatalf("a refused rewind left the turn %s", snap.Status)
	}
	if _, _, _, err := mgr.rewindTarget(protocol.RewindSessionRequest{SessionID: id, ToSequence: steer.Sequence}, "conversation"); err != nil {
		t.Fatalf("the conversation can go back to a steered message: %v", err)
	}
	sp.release(id)
	waitSettled(t, mgr, id)
}

// A client that lost the connection before the reply sends its steer again under the same ID, or as a message once it gave up steering.
func TestARepeatedSteerIsDeliveredOnce(t *testing.T) {
	again := func(t *testing.T, mgr *Manager, id string) {
		t.Helper()
		for range 2 {
			if _, err := mgr.Steer(protocol.SteerSessionRequest{SessionID: id, Text: "now", ClientMessageID: "cm-1"}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "now", ClientMessageID: "cm-1"}); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("into the turn", func(t *testing.T) {
		mgr, sp, _ := newOrchestrationManager(t)
		mgr.getRegistry().Register(&steerableProvider{scriptedProvider: sp})
		id := startGated(t, mgr, sp, "steerable")
		again(t, mgr, id)
		la, _ := mgr.lookup(id)
		la.mu.Lock()
		sent, queued := len(la.steerCh), len(la.snap.QueuedMessages)
		la.mu.Unlock()
		if sent != 1 || queued != 0 {
			t.Fatalf("the turn got %d messages and %d wait", sent, queued)
		}
		if got := userTexts(t, mgr, id); !slices.Equal(got, []string{"task", "[Steer] now"}) {
			t.Fatalf("messages shown: %q", got)
		}
		// The turn never read it, so it goes out with the next one, still under its ID.
		if err := mgr.Abort(id); err != nil {
			t.Fatal(err)
		}
		if q := waitStopped(t, mgr, id).QueuedMessages; len(q) != 1 || q[0].ClientMessageID != "cm-1" {
			t.Fatalf("queue after the stop: %+v", q)
		}
	})
	t.Run("into the queue", func(t *testing.T) {
		mgr, sp, _ := newOrchestrationManager(t)
		id := startGated(t, mgr, sp, "scripted")
		again(t, mgr, id)
		snap, _ := mgr.Get(id)
		if got := queuedTexts(snap); !slices.Equal(got, []string{"now"}) {
			t.Fatalf("queue: %q", got)
		}
	})
	t.Run("to an idle session", func(t *testing.T) {
		mgr, sp, _ := newOrchestrationManager(t)
		id := startGated(t, mgr, sp, "scripted")
		sp.release(id)
		waitSettled(t, mgr, id)
		again(t, mgr, id)
		waitSettled(t, mgr, id)
		if got := userTexts(t, mgr, id); !slices.Equal(got, []string{"task", "now"}) {
			t.Fatalf("messages sent: %q", got)
		}
	})
}

// What the user says in a call reaches the agent with a note on how to answer, whether it starts a turn, waits or joins one; the conversation and the queue show the words alone.
func TestSpokenMessagesTellOnlyTheAgent(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	id := startGated(t, mgr, sp, "scripted")
	snap, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "open the readme", Spoken: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := queuedTexts(snap); !slices.Equal(got, []string{"open the readme"}) || !snap.QueuedMessages[0].Spoken {
		t.Fatalf("queue: %+v", snap.QueuedMessages)
	}
	sp.release(id)
	waitStarted(t, sp, id)
	waitSettled(t, mgr, id)
	if got := userTexts(t, mgr, id); !slices.Equal(got, []string{"task", "open the readme"}) {
		t.Fatalf("conversation: %q", got)
	}
	reqs := sp.requestsFor(id)
	if len(reqs) != 2 || strings.Contains(reqs[0].Prompt, "kaji-voice-call") || !strings.HasPrefix(reqs[1].Prompt, "open the readme\n\n<kaji-voice-call>") {
		t.Fatalf("prompts: %+v", reqs)
	}

	steered := &steerableProvider{scriptedProvider: sp, take: 1}
	mgr.getRegistry().Register(steered)
	id = startGated(t, mgr, sp, steered.ID())
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "and run it", ActiveTurnBehavior: protocol.ActiveTurnSteer, Spoken: true}); err != nil {
		t.Fatal(err)
	}
	if got := userTexts(t, mgr, id); !slices.Equal(got, []string{"task", steerRowPrefix + "and run it"}) {
		t.Fatalf("conversation while it runs: %q", got)
	}
	// The turn did not read it, so it is sent after it, still as spoken.
	sp.release(id)
	waitStarted(t, sp, id)
	waitSettled(t, mgr, id)
	if reqs := sp.requestsFor(id); !strings.HasPrefix(reqs[len(reqs)-1].Prompt, "and run it\n\n<kaji-voice-call>") || strings.Count(reqs[len(reqs)-1].Prompt, "<kaji-voice-call>") != 1 {
		t.Fatalf("prompt after the turn: %q", reqs[len(reqs)-1].Prompt)
	}
}
