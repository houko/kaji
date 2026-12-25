//go:build !js

package session

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func attentionSignals(t *testing.T, mgr *Manager) chan AttentionSignal {
	t.Helper()
	signals := make(chan AttentionSignal, 16)
	t.Cleanup(mgr.Subscribe("waiting-test", Listener{OnAttention: func(sig AttentionSignal) { signals <- sig }}))
	return signals
}

func noSignal(t *testing.T, ch chan AttentionSignal, while string) {
	t.Helper()
	select {
	case sig := <-ch:
		t.Fatalf("announced %s of %s while %s", sig.Reason, sig.Session.Title, while)
	case <-time.After(50 * time.Millisecond):
	}
}

// finishedOnce waits for the finish of sessionID and makes sure that it is announced once.
func finishedOnce(t *testing.T, mgr *Manager, ch chan AttentionSignal, sessionID string) {
	t.Helper()
	sig := waitSignal(t, ch)
	if sig.Session.ID != sessionID || sig.Reason != protocol.AttentionFinished || sig.UnreadSince == nil || sig.Session.WaitingOn != nil {
		t.Fatalf("signal: %+v", sig)
	}
	if snap, _ := mgr.Get(sessionID); !snap.AttentionRequired || snap.AttentionReason != protocol.AttentionFinished || snap.WaitingOn != nil {
		t.Fatalf("after the finish: attention %q, waiting for %+v", snap.AttentionReason, snap.WaitingOn)
	}
	select {
	case sig := <-ch:
		t.Fatalf("a second signal: %+v", sig)
	case <-time.After(300 * time.Millisecond):
	}
}

// endLeadTurn runs one turn of the lead and returns it as that turn left it.
func endLeadTurn(t *testing.T, mgr *Manager, leadID string) protocol.SessionSnapshot {
	t.Helper()
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: leadID, Text: "coordinate"}); err != nil {
		t.Fatal(err)
	}
	return waitSettled(t, mgr, leadID)
}

func waitsForSessions(t *testing.T, mgr *Manager, sessionID string, want ...string) {
	t.Helper()
	slices.Sort(want)
	waitFor(t, "the sessions it waits for", func() bool {
		snap, _ := mgr.Get(sessionID)
		return snap.WaitingOn != nil && slices.Equal(snap.WaitingOn.SessionIDs, want)
	})
}

func TestLeadNotifiesOnceAfterAllItsSessions(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	signals := attentionSignals(t, mgr)
	a, b := startWorker(t, mgr, sp, lead.ID, "Alpha"), startWorker(t, mgr, sp, lead.ID, "Beta")

	snap := endLeadTurn(t, mgr, lead.ID)
	if snap.AttentionRequired || protocol.SessionStateBucket(snap) != protocol.BucketRunning {
		t.Fatalf("attention %q, bucket %s", snap.AttentionReason, protocol.SessionStateBucket(snap))
	}
	waitsForSessions(t, mgr, lead.ID, a, b)

	// The lead hears about the first one and ends that turn to wait for the other.
	sp.release(a)
	waitFor(t, "the lead's turn about Alpha", func() bool { return len(sp.requestsFor(lead.ID)) == 2 })
	waitDone(t, mgr, lead.ID, a)
	waitSettled(t, mgr, lead.ID)
	noSignal(t, signals, "Beta works")

	sp.release(b)
	waitFor(t, "the lead's turn about Beta", func() bool { return len(sp.requestsFor(lead.ID)) == 3 })
	finishedOnce(t, mgr, signals, lead.ID)
}

func TestWaitForGatheredSessionsCountsDown(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.orch.waitCheckInterval = 200 * time.Millisecond
	lead := createChild(t, mgr, "", "Lead")
	a, b := startWorker(t, mgr, sp, lead.ID, "Alpha"), startWorker(t, mgr, sp, lead.ID, "Beta")
	if _, err := mgr.GatherFinish(lead.ID, []string{a, b}); err != nil {
		t.Fatal(err)
	}
	endLeadTurn(t, mgr, lead.ID)
	waitsForSessions(t, mgr, lead.ID, a, b)
	sp.release(a)
	waitsForSessions(t, mgr, lead.ID, b)
	if got := sp.requestsFor(lead.ID); len(got) != 1 {
		t.Fatalf("the lead was woken: %q", got[1].Prompt)
	}
	sp.release(b)
	waitFor(t, "the finish", func() bool {
		snap, _ := mgr.Get(lead.ID)
		return snap.WaitingOn == nil && snap.AttentionReason == protocol.AttentionFinished
	})
}

// A wait that ends without a message leaves nobody to start the lead's next turn, so its finish is announced then.
func TestWaitThatEndsWithoutAMessageIsAnnounced(t *testing.T) {
	cases := map[string]func(t *testing.T, mgr *Manager, sp *scriptedProvider, leadID, childID string){
		"the subscription is dropped": func(t *testing.T, mgr *Manager, _ *scriptedProvider, leadID, childID string) {
			mgr.UnsubscribeFinish(leadID, childID)
		},
		"the message is not delivered": func(t *testing.T, mgr *Manager, sp *scriptedProvider, leadID, childID string) {
			la, _ := mgr.lookup(leadID)
			la.mu.Lock()
			la.moving = true
			la.mu.Unlock()
			sp.release(childID)
		},
		"the child is archived with nobody told": func(t *testing.T, mgr *Manager, _ *scriptedProvider, _, childID string) {
			la, _ := mgr.lookup(childID)
			la.mu.Lock()
			la.snap.Archived = true
			la.mu.Unlock()
		},
		"the child is gone": func(t *testing.T, mgr *Manager, _ *scriptedProvider, _, childID string) {
			mgr.mu.Lock()
			delete(mgr.sessions, childID)
			mgr.mu.Unlock()
		},
	}
	for name, end := range cases {
		t.Run(name, func(t *testing.T) {
			mgr, sp, _ := newOrchestrationManager(t)
			mgr.orch.waitCheckInterval = 200 * time.Millisecond
			lead := createChild(t, mgr, "", "Lead")
			signals := attentionSignals(t, mgr)
			child := startWorker(t, mgr, sp, lead.ID, "Alpha")
			defer sp.release(child)
			endLeadTurn(t, mgr, lead.ID)
			time.Sleep(500 * time.Millisecond)
			noSignal(t, signals, "Alpha works")
			end(t, mgr, sp, lead.ID, child)
			finishedOnce(t, mgr, signals, lead.ID)
			if n := len(sp.requestsFor(lead.ID)); n != 1 {
				t.Fatalf("the lead ran %d turns", n)
			}
		})
	}
}

func TestDeletedChildWakesTheLeadWhichThenFinishes(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	signals := attentionSignals(t, mgr)
	child := startWorker(t, mgr, sp, lead.ID, "Alpha")
	endLeadTurn(t, mgr, lead.ID)
	noSignal(t, signals, "Alpha works")
	if err := mgr.Delete(child); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the lead's turn about the closed child", func() bool { return len(sp.requestsFor(lead.ID)) == 2 })
	finishedOnce(t, mgr, signals, lead.ID)
}

func TestWaitForALockIsNotAFinish(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	mgr.orch.waitCheckInterval = 200 * time.Millisecond
	var waits atomic.Bool
	waits.Store(true)
	mgr.SetLockWaits(func(string) (string, bool) {
		if !waits.Load() {
			return "", false
		}
		return "build", true
	})
	lead := createChild(t, mgr, "", "Lead")
	signals := attentionSignals(t, mgr)
	if snap := endLeadTurn(t, mgr, lead.ID); snap.WaitingOn == nil || snap.WaitingOn.Lock != "build" {
		t.Fatalf("waiting for %+v", snap.WaitingOn)
	}
	time.Sleep(500 * time.Millisecond)
	noSignal(t, signals, "it waits for the lock")
	// Its place in the queue is given up without a message.
	waits.Store(false)
	finishedOnce(t, mgr, signals, lead.ID)
}

func TestWaitForBackgroundSubagentsIsNotAFinish(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	mgr.orch.waitCheckInterval = 200 * time.Millisecond
	mgr.orch.ownTurnGrace = 800 * time.Millisecond
	lead := createChild(t, mgr, "", "Lead")
	signals := attentionSignals(t, mgr)
	r := &sessionReporter{m: mgr, sessionID: lead.ID, provider: "scripted"}
	subagent := func(status protocol.ProviderSubagentStatus) {
		r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "sub", Status: status, Background: true})
	}
	subagent(protocol.ProviderSubagentRunning)
	if snap := endLeadTurn(t, mgr, lead.ID); snap.WaitingOn == nil || snap.WaitingOn.Subagents != 1 {
		t.Fatalf("waiting for %+v", snap.WaitingOn)
	}
	subagent(protocol.ProviderSubagentCompleted)
	time.Sleep(400 * time.Millisecond)
	noSignal(t, signals, "the provider's own turn is due")
	// No such turn comes.
	finishedOnce(t, mgr, signals, lead.ID)
}

func TestBackgroundCommandIsNotAWait(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	signals := attentionSignals(t, mgr)
	r := &sessionReporter{m: mgr, sessionID: lead.ID, provider: "scripted"}
	r.OnBackgroundWork([]providers.BackgroundWorkInput{{ID: "dev", Kind: protocol.BackgroundWorkKindShell, Command: "npm run dev"}})
	endLeadTurn(t, mgr, lead.ID)
	finishedOnce(t, mgr, signals, lead.ID)
}

// What needs the user is announced although other sessions still work.
func TestWaitDoesNotHideWhatNeedsTheUser(t *testing.T) {
	t.Run("the user stops the lead", func(t *testing.T) {
		mgr, sp, _ := newOrchestrationManager(t)
		lead := createChild(t, mgr, "", "Lead")
		signals := attentionSignals(t, mgr)
		defer sp.release(startWorker(t, mgr, sp, lead.ID, "Alpha"))
		startLead(t, mgr, sp, lead.ID)
		if err := mgr.Abort(lead.ID); err != nil {
			t.Fatal(err)
		}
		finishedOnce(t, mgr, signals, lead.ID)
	})
	t.Run("a child needs a permission", func(t *testing.T) {
		mgr, sp, _ := newOrchestrationManager(t)
		lead := createChild(t, mgr, "", "Lead")
		signals := attentionSignals(t, mgr)
		defer sp.release(startWorker(t, mgr, sp, lead.ID, "Alpha"))
		child := createChild(t, mgr, lead.ID, "Beta")
		if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "needs-permission", SourceSessionID: lead.ID, NotifyOnFinish: true}); err != nil {
			t.Fatal(err)
		}
		// The lead's turn about it ends without an answer.
		finishedOnce(t, mgr, signals, lead.ID)
		if err := mgr.Abort(child.ID); err != nil {
			t.Fatal(err)
		}
		waitDone(t, mgr, lead.ID, child.ID)
		waitSettled(t, mgr, lead.ID)
	})
}

func TestWaitIsTakenUpAgainAfterARestart(t *testing.T) {
	mgr, sp, st := newOrchestrationManager(t)
	lead, locked := createChild(t, mgr, "", "Lead"), createChild(t, mgr, "", "Locked")
	locks := func(id string) (string, bool) { return "build", id == locked.ID }
	mgr.SetLockWaits(locks)
	child := startWorker(t, mgr, sp, lead.ID, "Alpha")
	defer sp.release(child)
	endLeadTurn(t, mgr, lead.ID)
	endLeadTurn(t, mgr, locked.ID)
	waitsForSessions(t, mgr, lead.ID, child)

	// The child's turn is lost with the daemon, the place in the lock's queue is not.
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(sp)
	again, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	again.SetLockWaits(locks)
	signals := attentionSignals(t, again)
	select {
	case sig := <-signals:
		if sig.Session.ID != lead.ID || sig.Reason != protocol.AttentionFinished {
			t.Fatalf("signal: %+v", sig)
		}
	case <-time.After(3 * waitCheckInterval):
		t.Fatal("the lead's finish was never announced")
	}
	noSignal(t, signals, "the other waits for the lock")
	if snap, _ := again.Get(locked.ID); snap.WaitingOn == nil || snap.WaitingOn.Lock != "build" {
		t.Fatalf("waiting for %+v", snap.WaitingOn)
	}
}

func TestWaitingChildIsNotArchivedAsFinished(t *testing.T) {
	waiting := protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, WaitingOn: &protocol.SessionWaitingOn{Lock: "build"}}
	if isFinishedChild(waiting) {
		t.Fatal("a session that waits for a lock counts as finished")
	}
}
