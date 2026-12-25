//go:build !js

package session

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func finishRows(t *testing.T, mgr *Manager, sessionID string) []protocol.TimelineRow {
	t.Helper()
	var out []protocol.TimelineRow
	for _, name := range []string{"session_finished", "session_errored", "session_closed"} {
		out = append(out, toolRows(t, mgr, sessionID, name)...)
	}
	return out
}

// startLead gives the lead a turn that runs until its gate is released, as the turn that calls wait_for_session does.
func startLead(t *testing.T, mgr *Manager, sp *scriptedProvider, leadID string) {
	t.Helper()
	sp.gate(leadID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: leadID, Text: "coordinate"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, leadID)
}

func TestStoppingAnSessionDoesNotWakeTheOneThatStoppedIt(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead, watcher := createChild(t, mgr, "", "Lead"), createChild(t, mgr, "", "Watcher")
	child := startWorker(t, mgr, sp, lead.ID, "Alpha")
	mgr.SubscribeFinish(watcher.ID, child)
	if err := mgr.AbortFor(lead.ID, child); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the end to be reported", func() bool { return len(mgr.subsForChild(child)) == 0 })
	if rows := finishRows(t, mgr, watcher.ID); len(rows) != 1 || !strings.Contains(rows[0].Item.Detail.Output, "was canceled") {
		t.Fatalf("the watcher heard %+v", rows)
	}
	if rows := finishRows(t, mgr, lead.ID); len(rows) != 0 {
		t.Fatalf("the lead was woken by its own stop: %q", rows[0].Item.Detail.Output)
	}

	// The user stops the next one, which the lead has to hear.
	other := startWorker(t, mgr, sp, lead.ID, "Beta")
	if err := mgr.Abort(other); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the notice of the user's stop", func() bool { return len(finishRows(t, mgr, lead.ID)) == 1 })
}

func TestStoppingAnSessionBetweenTurnsKeepsFollowingIt(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.SetLockWaits(func(string) (string, bool) { return "build", true })
	lead := createChild(t, mgr, "", "Lead")
	child := startWorker(t, mgr, sp, lead.ID, "Alpha")
	sp.release(child)
	waitSettled(t, mgr, child)
	waitFor(t, "the lead to follow the child", func() bool {
		subs := mgr.FinishSubscriptions(lead.ID)
		return len(subs) == 1 && subs[0].FollowingSince != nil
	})
	// The child still waits for its lock, so its work goes on after this.
	if err := mgr.AbortFor(lead.ID, child); err != nil {
		t.Fatal(err)
	}
	if subs := mgr.FinishSubscriptions(lead.ID); len(subs) != 1 {
		t.Fatalf("subscriptions: %+v", subs)
	}
}

func TestWaitedEndIsNotReportedAgain(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	ctx := t.Context()
	lead := createChild(t, mgr, "", "Lead")
	a, b, c := startWorker(t, mgr, sp, lead.ID, "Alpha"), startWorker(t, mgr, sp, lead.ID, "Beta"), startWorker(t, mgr, sp, lead.ID, "Gamma")
	startLead(t, mgr, sp, lead.ID)
	queued := func() []protocol.QueuedMessage {
		snap, _ := mgr.Get(lead.ID)
		return snap.QueuedMessages
	}

	// The lead waits before the end.
	got := make(chan protocol.WaitForFinishResponse, 1)
	go func() {
		res, _ := mgr.WaitForSession(ctx, lead.ID, a)
		got <- res
	}()
	waitFor(t, "the wait", func() bool {
		la, _ := mgr.lookup(a)
		la.mu.Lock()
		defer la.mu.Unlock()
		return len(la.finishChans) == 1
	})
	sp.release(a)
	if res := <-got; res.TimedOut || !strings.Contains(res.LastMessage, "done: work on Alpha") {
		t.Fatalf("wait: %+v", res)
	}
	waitDone(t, mgr, lead.ID, a)
	if q := queued(); len(q) != 0 {
		t.Fatalf("queued although the lead waited for it: %+v", q)
	}

	// The notice is queued before the lead waits.
	sp.release(b)
	waitDone(t, mgr, lead.ID, b)
	if q := queued(); len(q) != 1 {
		t.Fatalf("queue: %+v", q)
	}
	if _, err := mgr.WaitForSession(ctx, lead.ID, b); err != nil {
		t.Fatal(err)
	}
	if q := queued(); len(q) != 0 {
		t.Fatalf("the queued notice stayed: %+v", q)
	}

	// A stopped turn reads like a finished one in the result of the wait, so its notice stays.
	if err := mgr.Abort(c); err != nil {
		t.Fatal(err)
	}
	waitDone(t, mgr, lead.ID, c)
	if _, err := mgr.WaitForSession(ctx, lead.ID, c); err != nil {
		t.Fatal(err)
	}
	if q := queued(); len(q) != 1 || !strings.Contains(q[0].Text, "was canceled") {
		t.Fatalf("queue after a stop: %+v", q)
	}
	sp.release(lead.ID)
	waitFor(t, "the notice of the stop", func() bool { return len(finishRows(t, mgr, lead.ID)) == 1 })
}

func TestWaitKeepsNoticesItDidNotReplace(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	a, b := startWorker(t, mgr, sp, lead.ID, "Alpha"), startWorker(t, mgr, sp, lead.ID, "Beta")

	// The caller's turn is over, so nobody reads what the wait returns.
	sp.release(a)
	if _, err := mgr.WaitForSession(t.Context(), lead.ID, a); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the notice", func() bool { return len(finishRows(t, mgr, lead.ID)) == 1 })
	waitStarted(t, sp, lead.ID)
	waitSettled(t, mgr, lead.ID)

	// A wait that gave up saw no end.
	startLead(t, mgr, sp, lead.ID)
	expired, cancel := context.WithCancel(t.Context())
	cancel()
	if res, err := mgr.WaitForSession(expired, lead.ID, b); err != nil || !res.TimedOut {
		t.Fatalf("wait: %+v %v", res, err)
	}
	sp.release(b)
	waitDone(t, mgr, lead.ID, b)

	// The notice was merged with another message, which must not go with it.
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: lead.ID, Text: "and write the changelog"}); err != nil {
		t.Fatal(err)
	}
	snap, _ := mgr.Get(lead.ID)
	if len(snap.QueuedMessages) != 2 {
		t.Fatalf("queue: %+v", snap.QueuedMessages)
	}
	if _, err := mgr.MergeQueuedMessages(lead.ID, "", []string{snap.QueuedMessages[0].ID, snap.QueuedMessages[1].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.WaitForSession(t.Context(), lead.ID, b); err != nil {
		t.Fatal(err)
	}
	if snap, _ = mgr.Get(lead.ID); len(snap.QueuedMessages) != 1 || !strings.Contains(snap.QueuedMessages[0].Text, "changelog") {
		t.Fatalf("queue after the wait: %+v", snap.QueuedMessages)
	}
	sp.release(lead.ID)
	waitSettled(t, mgr, lead.ID)
}

// endWithSubagent ends a turn of a new child of leadID while the provider's subagent "sub" still works in the background.
func endWithSubagent(t *testing.T, mgr *Manager, sp *scriptedProvider, leadID string) (string, *sessionReporter) {
	t.Helper()
	child := startWorker(t, mgr, sp, leadID, "Alpha")
	r := &sessionReporter{m: mgr, sessionID: child, provider: "scripted"}
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "sub", Status: protocol.ProviderSubagentRunning, Background: true})
	sp.release(child)
	waitSettled(t, mgr, child)
	waitFor(t, "the lead to follow the child", func() bool {
		subs := mgr.FinishSubscriptions(leadID)
		return len(subs) == 1 && subs[0].FollowingSince != nil
	})
	if rows := finishRows(t, mgr, leadID); len(rows) != 0 {
		t.Fatalf("reported while its subagent works: %q", rows[0].Item.Detail.Output)
	}
	return child, r
}

func TestChildWithBackgroundSubagentReportsOnce(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	_, r := endWithSubagent(t, mgr, sp, lead.ID)
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "sub", Status: protocol.ProviderSubagentCompleted})
	_, sink, done, ok := r.StartAutonomousTurn()
	if !ok {
		t.Fatal("the provider could not go on")
	}
	sink.OnAssistantDelta("all files read")
	done(providers.TurnResult{}, nil)
	waitFor(t, "the finish notice", func() bool { return len(finishRows(t, mgr, lead.ID)) == 1 })
	if out := finishRows(t, mgr, lead.ID)[0].Item.Detail.Output; !strings.Contains(out, "all files read") {
		t.Fatalf("notice: %q", out)
	}
	if subs := mgr.FinishSubscriptions(lead.ID); len(subs) != 0 {
		t.Fatalf("subscriptions left: %+v", subs)
	}
}

func TestChildThatStaysIdleAfterItsSubagentIsReported(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.orch.ownTurnGrace = 20 * time.Millisecond
	lead := createChild(t, mgr, "", "Lead")
	_, r := endWithSubagent(t, mgr, sp, lead.ID)
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "sub", Status: protocol.ProviderSubagentFailed})
	waitFor(t, "the finish notice", func() bool { return len(finishRows(t, mgr, lead.ID)) == 1 })
}

func TestSubagentLostInARestartDoesNotHoldTheNotice(t *testing.T) {
	mgr, sp, st := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	child, _ := endWithSubagent(t, mgr, sp, lead.ID)
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(sp)
	again, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	// What the timer armed by the load does.
	again.reportSettled(child)
	if rows := finishRows(t, again, lead.ID); len(rows) != 1 {
		t.Fatalf("notices after the restart: %+v", rows)
	}
	waitSettled(t, again, lead.ID)
}

func TestForegroundSubagentDoesNotHoldTheNotice(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	child := startWorker(t, mgr, sp, lead.ID, "Alpha")
	r := &sessionReporter{m: mgr, sessionID: child, provider: "scripted"}
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "sub", Status: protocol.ProviderSubagentRunning})
	sp.release(child)
	waitFor(t, "the finish notice", func() bool { return len(finishRows(t, mgr, lead.ID)) == 1 })
}
