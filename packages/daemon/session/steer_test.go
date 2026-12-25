//go:build !js

package session

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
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
	snap, err := mgr.Steer(id, "now")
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
				if _, err := mgr.Steer(id, text); err != nil {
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
	if _, err := mgr.Steer(id, "now"); err != nil {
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

func TestSteerWaitsBehindACompaction(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	id := startGated(t, mgr, sp, "scripted")
	la, _ := mgr.lookup(id)
	la.mu.Lock()
	la.snap.QueuedMessages = []protocol.QueuedMessage{compactionQueued(id, protocol.CompactionOverflow, ""), {ID: "q-later", Text: "later"}}
	la.mu.Unlock()
	snap, err := mgr.Steer(id, "now")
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
	if _, err := mgr.Steer(id, "now"); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, id)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(retired, []bool{false, true}) {
		t.Fatalf("the steered row was sent as retired = %v", retired)
	}
}
