//go:build !js

package session

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// askingChild gives leadID a child that asks for a permission, and returns the child and the request.
func askingChild(t *testing.T, mgr *Manager, leadID, title string) (string, string) {
	t.Helper()
	child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: leadID, NotifyOnFinish: true, Prompt: "needs-permission " + title, Config: protocol.SessionConfig{Provider: "scripted", Title: title}})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	waitFor(t, "the request of "+title, func() bool {
		snap, _ := mgr.Get(child.ID)
		if len(snap.PendingPermissions) == 1 {
			id = snap.PendingPermissions[0].ID
		}
		return id != ""
	})
	return child.ID, id
}

func allow(t *testing.T, mgr *Manager, sessionID, requestID string) {
	t.Helper()
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: sessionID, PermissionID: requestID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
}

func queueText(mgr *Manager, sessionID string) string {
	snap, _ := mgr.Get(sessionID)
	return strings.Join(queuedTexts(snap), "\n---\n")
}

func TestAnsweredPermissionLeavesTheQueueOfTheParent(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	startLead(t, mgr, sp, lead.ID)
	a, askA := askingChild(t, mgr, lead.ID, "Alpha")
	_, askB := askingChild(t, mgr, lead.ID, "Beta")
	waitFor(t, "both notices", func() bool {
		q := queueText(mgr, lead.ID)
		return strings.Contains(q, askA) && strings.Contains(q, askB)
	})
	allow(t, mgr, a, askA)
	if q := queueText(mgr, lead.ID); strings.Contains(q, askA) || !strings.Contains(q, askB) {
		t.Fatalf("queue after Alpha got its answer: %s", q)
	}
	waitDone(t, mgr, lead.ID, a)
	if q := queueText(mgr, lead.ID); !strings.Contains(q, "(Alpha) finished") {
		t.Fatalf("queue after Alpha's end: %s", q)
	}
}

// The user can answer in the moment between the request and the notice about it.
func TestPermissionAnsweredBeforeItsNoticeIsNotReported(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	startLead(t, mgr, sp, lead.ID)
	mgr.Subscribe("user", Listener{OnSessionUpdate: func(snap protocol.SessionSnapshot) {
		for _, p := range snap.PendingPermissions {
			_ = mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: snap.ID, PermissionID: p.ID, Decision: protocol.PermissionAllowOnce})
		}
	}})
	child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: lead.ID, NotifyOnFinish: true, Prompt: "needs-permission cleanup", Config: protocol.SessionConfig{Provider: "scripted", Title: "Alpha"}})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, mgr, lead.ID, child.ID)
	if q := queueText(mgr, lead.ID); strings.Contains(q, "needs permission") || !strings.Contains(q, "(Alpha) finished") {
		t.Fatalf("queue: %s", q)
	}
}

func TestEditedPermissionNoticeStays(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	startLead(t, mgr, sp, lead.ID)
	child, ask := askingChild(t, mgr, lead.ID, "Alpha")
	waitFor(t, "the notice", func() bool { return strings.Contains(queueText(mgr, lead.ID), ask) })
	snap, _ := mgr.Get(lead.ID)
	if _, err := mgr.UpdateQueuedMessage(lead.ID, "", snap.QueuedMessages[0].ID, "deny it and write the changelog"); err != nil {
		t.Fatal(err)
	}
	allow(t, mgr, child, ask)
	if q := queueText(mgr, lead.ID); !strings.Contains(q, "changelog") {
		t.Fatalf("queue: %s", q)
	}
}

func TestStoppedChildTakesItsPermissionNoticeBack(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	startLead(t, mgr, sp, lead.ID)
	child, ask := askingChild(t, mgr, lead.ID, "Alpha")
	waitFor(t, "the notice", func() bool { return strings.Contains(queueText(mgr, lead.ID), ask) })
	if err := mgr.AbortFor(lead.ID, child); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "an empty queue", func() bool { return queueText(mgr, lead.ID) == "" })
}

func TestOrphanAsksTheUser(t *testing.T) {
	for _, tc := range []struct {
		name string
		// part does to the parent, or the one above it, what the case is about.
		part func(mgr *Manager, top, parent string) error
		want bool
	}{
		{"the parent is there", func(*Manager, string, string) error { return nil }, false},
		{"the parent is archived", func(m *Manager, _, parent string) error { _, err := m.Archive(parent, true); return err }, true},
		{"the parent is deleted", func(m *Manager, _, parent string) error { return m.Delete(parent) }, true},
		{"the parent is closed", func(m *Manager, _, parent string) error {
			la, _ := m.lookup(parent)
			la.mu.Lock()
			la.snap.Status = protocol.SessionStatusClosed
			la.mu.Unlock()
			return nil
		}, true},
		{"only the one above the parent is archived", func(m *Manager, top, _ string) error { _, err := m.Archive(top, true); return err }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, _, _ := newOrchestrationManager(t)
			top := createChild(t, mgr, "", "Top")
			parent := createChild(t, mgr, top.ID, "Parent")
			child := createChild(t, mgr, parent.ID, "Child")
			if err := tc.part(mgr, top.ID, parent.ID); err != nil {
				t.Fatal(err)
			}
			signals := attentionSignals(t, mgr)
			send(t, mgr, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "needs-permission cleanup"})
			if !tc.want {
				waitFor(t, "the request", func() bool { return len(mgr.PendingPermissions()) == 1 })
				noSignal(t, signals, "its parent can hear it")
				return
			}
			if sig := waitSignal(t, signals); sig.Session.ID != child.ID || sig.Reason != protocol.AttentionPermission {
				t.Fatalf("signal: %+v", sig)
			}
			allow(t, mgr, child.ID, mgr.PendingPermissions()[0].Request.ID)
			finishedOnce(t, mgr, signals, child.ID)
		})
	}
}

// crash starts another manager on the store as the daemon does after it went away without a word. The turns of the old one stay blocked at their gates.
func crash(t *testing.T, st *store.Store, sp *scriptedProvider, host providers.SessionHost) *Manager {
	t.Helper()
	reg := providers.NewRegistryWithSessions(protocol.DaemonConfig{}, "", host)
	reg.Register(sp)
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

func toldInterrupted(t *testing.T, mgr *Manager, sessionID string) int {
	t.Helper()
	n := 0
	for _, r := range finishRows(t, mgr, sessionID) {
		if strings.Contains(r.Item.Detail.Output, "was interrupted") {
			n++
		}
	}
	return n
}

func TestCutChildTellsItsParent(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprintf("more work queued: %v", queued), func(t *testing.T) {
			old, sp, st := newOrchestrationManager(t)
			lead := createChild(t, old, "", "Lead")
			child := startWorker(t, old, sp, lead.ID, "Alpha")
			if queued {
				send(t, old, protocol.SendSessionMessageRequest{SessionID: child, Text: "and then the docs"})
			}
			endLeadTurn(t, old, lead.ID)
			waitsForSessions(t, old, lead.ID, child)

			mgr := crash(t, st, sp, nil)
			signals := attentionSignals(t, mgr)
			mgr.ResumeRecoveredSessions("")
			waitFor(t, "the notice", func() bool { return toldInterrupted(t, mgr, lead.ID) == 1 })
			finishedOnce(t, mgr, signals, lead.ID)
			if subs := mgr.FinishSubscriptions(lead.ID); len(subs) != 0 {
				t.Fatalf("subscriptions left: %+v", subs)
			}
			mgr.ResumeRecoveredSessions("")
			waitSettled(t, mgr, lead.ID)
			if n := toldInterrupted(t, mgr, lead.ID); n != 1 {
				t.Fatalf("told %d times", n)
			}
		})
	}
}

// A daemon that cannot open its port settles the cut turns and goes away before it tells anyone.
func TestCutChildIsToldByTheDaemonAfterNext(t *testing.T) {
	old, sp, st := newOrchestrationManager(t)
	lead := createChild(t, old, "", "Lead")
	startWorker(t, old, sp, lead.ID, "Alpha")
	crash(t, st, sp, nil)
	mgr := crash(t, st, sp, nil)
	mgr.ResumeRecoveredSessions("")
	waitFor(t, "the notice", func() bool { return toldInterrupted(t, mgr, lead.ID) == 1 })
	waitSettled(t, mgr, lead.ID)
}

func TestCutChildOfAGroupLetsTheOthersThrough(t *testing.T) {
	old, sp, st := newOrchestrationManager(t)
	lead := createChild(t, old, "", "Lead")
	a, b := startWorker(t, old, sp, lead.ID, "Alpha"), startWorker(t, old, sp, lead.ID, "Beta")
	if _, err := old.GatherFinish(lead.ID, []string{a, b}); err != nil {
		t.Fatal(err)
	}
	sp.release(a)
	waitDone(t, old, lead.ID, a)

	mgr := crash(t, st, sp, nil)
	mgr.ResumeRecoveredSessions("")
	waitFor(t, "the gathered message", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	got := sp.requestsFor(lead.ID)[0].Prompt
	for _, want := range []string{"All 2 sessions", "done: work on Alpha", "(Beta) was interrupted"} {
		if !strings.Contains(got, want) {
			t.Fatalf("message lacks %q: %s", want, got)
		}
	}
	waitSettled(t, mgr, lead.ID)
}

func TestChildThatGoesOnIsNotReportedAsCut(t *testing.T) {
	t.Run("the daemon continues it", func(t *testing.T) {
		old, sp, st := newOrchestrationManager(t)
		lead := createChild(t, old, "", "Lead")
		child := startWorker(t, old, sp, lead.ID, "Alpha")
		old.CaptureRunningForRestart()
		mgr := crash(t, st, sp, nil)
		mgr.ResumeRecoveredSessions("")
		if len(finishRows(t, mgr, lead.ID)) != 0 || len(mgr.subsForChild(child)) != 1 {
			t.Fatal("the lead does not follow its child any more")
		}
	})
	t.Run("its worker lives", func(t *testing.T) {
		old, sp, st := newOrchestrationManager(t)
		lead := createChild(t, old, "", "Lead")
		child := startWorker(t, old, sp, lead.ID, "Alpha")
		snap, _ := old.Get(child)
		host := survivingTurn{turnID: snap.ActiveTurnID, end: make(chan struct{})}
		mgr := crash(t, st, sp, host)
		mgr.ReattachSessions()
		mgr.ResumeRecoveredSessions("")
		if rows := finishRows(t, mgr, lead.ID); len(rows) != 0 {
			t.Fatalf("told while the child works: %q", rows[0].Item.Detail.Output)
		}
		close(host.end)
		waitFor(t, "the end", func() bool { return len(finishRows(t, mgr, lead.ID)) == 1 })
		if n := toldInterrupted(t, mgr, lead.ID); n != 0 {
			t.Fatal("told that the child was interrupted")
		}
		waitSettled(t, mgr, lead.ID)
	})
	t.Run("the message held for the restart is about to run", func(t *testing.T) {
		old, sp, st := newOrchestrationManager(t)
		lead := createChild(t, old, "", "Lead")
		child := startWorker(t, old, sp, lead.ID, "Alpha")
		cut := crash(t, st, sp, nil)
		cut.ResumeRecoveredSessions("")
		waitFor(t, "the notice", func() bool { return toldInterrupted(t, cut, lead.ID) == 1 })
		waitSettled(t, cut, lead.ID)
		cut.HoldTurns(true)
		if _, err := cut.Deliver(protocol.SendSessionMessageRequest{SessionID: child, Text: "try again", SourceSessionID: lead.ID, NotifyOnFinish: true}); err != nil {
			t.Fatal(err)
		}
		mgr := crash(t, st, sp, nil)
		mgr.ResumeRecoveredSessions("")
		if n := toldInterrupted(t, mgr, lead.ID); n != 1 || len(mgr.subsForChild(child)) != 1 {
			t.Fatalf("told %d times about one crash", n)
		}
	})
}

// idleWorkers is a session host whose workers outlived the daemon without a turn. What they did meanwhile is applied once drain is called.
type idleWorkers struct {
	survivingTurn
	mu      sync.Mutex
	drained []func()
}

func (h *idleWorkers) LiveTurns(string) ([]providers.LiveTurn, bool) { return nil, true }

func (h *idleWorkers) ResumeSession(_ providers.TurnRequest, drained func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drained = append(h.drained, drained)
}

func (h *idleWorkers) drain() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, fn := range h.drained {
		fn()
	}
	h.drained = nil
}

// A worker that waits between two turns outlives a daemon that ends before it handed over the next one.
func TestCutChildWithALiveWorkerTellsItsParent(t *testing.T) {
	for _, tc := range []struct {
		name string
		// early has the workers done before the callers are told.
		early, leadCut bool
	}{
		{"the callers are told first", false, false}, {"the worker is done first", true, false}, {"the lead was cut too", false, true}, {"the lead was cut too and the worker is done first", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old, sp, st := newOrchestrationManager(t)
			lead := createChild(t, old, "", "Lead")
			startWorker(t, old, sp, lead.ID, "Alpha")
			before := 0
			if tc.leadCut {
				startLead(t, old, sp, lead.ID)
				before = 1
			}
			host := &idleWorkers{}
			mgr := crash(t, st, sp, host)
			mgr.ReattachSessions()
			if tc.early {
				host.drain()
			}
			mgr.ResumeRecoveredSessions("")
			host.drain()
			waitFor(t, "the end of the subscription", func() bool { return len(mgr.FinishSubscriptions(lead.ID)) == 0 })
			if tc.leadCut {
				if q := queueText(mgr, lead.ID); strings.Count(q, "(Alpha) was interrupted") != 1 || len(sp.requestsFor(lead.ID)) != before {
					t.Fatalf("%d turns, queue: %s", len(sp.requestsFor(lead.ID)), q)
				}
				return
			}
			waitSettled(t, mgr, lead.ID)
			if n := toldInterrupted(t, mgr, lead.ID); n != 1 {
				t.Fatalf("told %d times", n)
			}
		})
	}
}

// The user decides whether a session goes on whose own turn the crash cut off.
func TestCutParentIsNotStartedByItsCutChildren(t *testing.T) {
	for _, gathered := range []bool{false, true} {
		t.Run(fmt.Sprintf("gathered: %v", gathered), func(t *testing.T) {
			old, sp, st := newOrchestrationManager(t)
			lead := createChild(t, old, "", "Lead")
			a, b := startWorker(t, old, sp, lead.ID, "Alpha"), startWorker(t, old, sp, lead.ID, "Beta")
			if gathered {
				if _, err := old.GatherFinish(lead.ID, []string{a, b}); err != nil {
					t.Fatal(err)
				}
			}
			startLead(t, old, sp, lead.ID)

			mgr := crash(t, st, sp, nil)
			mgr.ResumeRecoveredSessions("")
			snap, _ := mgr.Get(lead.ID)
			if q := queueText(mgr, lead.ID); snap.ActiveTurnID != "" || !strings.Contains(q, "(Alpha) was interrupted") || !strings.Contains(q, "(Beta) was interrupted") {
				t.Fatalf("turn %q, queue: %s", snap.ActiveTurnID, q)
			}
			if n := len(sp.requestsFor(lead.ID)); n != 1 {
				t.Fatalf("the lead got %d turns, want the one that was cut", n)
			}
			if subs := mgr.FinishSubscriptions(lead.ID); len(subs) != 0 {
				t.Fatalf("subscriptions left: %+v", subs)
			}
		})
	}
}

// The swarm settles its own workers, so the parent hears of each once, and one that was cut too is not started by it either.
func TestCutSwarmWorkerIsReportedOnce(t *testing.T) {
	for _, leadCut := range []bool{false, true} {
		t.Run(fmt.Sprintf("lead cut: %v", leadCut), func(t *testing.T) {
			old, sp, st := newOrchestrationManager(t)
			lead := createChild(t, old, "", "Lead")
			w := createChild(t, old, lead.ID, "Alpha")
			openSwarm(t, old, lead.ID, map[string]SwarmWorker{w.ID: {Branch: "kaji/a"}}, w.ID)
			// Its retries are used up.
			old.editSwarmTask(old.FinishSubscriptions(lead.ID)[0].ID, func(s *store.FinishSubscription) bool { s.Retries = protocol.DefaultSwarmRetries; return true })
			sp.gate(w.ID)
			deliver(t, old, w.ID, "do a")
			waitStarted(t, sp, w.ID)
			before := 0
			if leadCut {
				startLead(t, old, sp, lead.ID)
				before = 1
			}
			mgr := crash(t, st, sp, nil)
			mgr.ResumeRecoveredSessions("")
			waitFor(t, "the end of the subscription", func() bool { return len(mgr.FinishSubscriptions(lead.ID)) == 0 })
			if leadCut {
				waitFor(t, "the message", func() bool { return queueText(mgr, lead.ID) != "" })
				if q := queueText(mgr, lead.ID); strings.Count(q, "(Alpha)") != 1 || len(sp.requestsFor(lead.ID)) != before {
					t.Fatalf("%d turns, queue: %s", len(sp.requestsFor(lead.ID)), q)
				}
				return
			}
			waitFor(t, "the turn about it", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
			waitSettled(t, mgr, lead.ID)
			if reqs := sp.requestsFor(lead.ID); len(reqs) != 1 || strings.Count(reqs[0].Prompt, "(Alpha)") != 1 {
				t.Fatalf("%d turns, the first about %s", len(reqs), reqs[0].Prompt)
			}
		})
	}
}

// The daemon also ended between the end of the last worker and the message about it. The lead, whose turn was cut off, finds the message and starts no turn by itself.
func TestCutLeadWaitsWithTheReportsItMissed(t *testing.T) {
	old, sp, st := newOrchestrationManager(t)
	lead := createChild(t, old, "", "Lead")
	w := createChild(t, old, lead.ID, "Alpha")
	openSwarm(t, old, lead.ID, map[string]SwarmWorker{w.ID: {Branch: "kaji/a"}}, w.ID)
	startLead(t, old, sp, lead.ID)
	old.editSwarmTask(old.FinishSubscriptions(lead.ID)[0].ID, func(s *store.FinishSubscription) bool {
		s.Done, s.Report = true, "Alpha finished."
		return true
	})
	mgr := crash(t, st, sp, nil)
	waitFor(t, "the message", func() bool { return strings.Contains(queueText(mgr, lead.ID), "Alpha finished.") })
	if n := len(sp.requestsFor(lead.ID)); n != 1 {
		t.Fatalf("%d turns of the lead, want only the one that was cut off", n)
	}
}

// A request ends with the daemon that asked it; a turn that goes on asks again.
func TestRestartTakesPermissionNoticesBack(t *testing.T) {
	old, sp, st := newOrchestrationManager(t)
	lead := createChild(t, old, "", "Lead")
	startLead(t, old, sp, lead.ID)
	_, ask := askingChild(t, old, lead.ID, "Alpha")
	waitFor(t, "the notice", func() bool { return strings.Contains(queueText(old, lead.ID), ask) })
	send(t, old, protocol.SendSessionMessageRequest{SessionID: lead.ID, Text: "and the changelog"})
	mgr := crash(t, st, sp, nil)
	if q := queueText(mgr, lead.ID); q != "and the changelog" {
		t.Fatalf("queue: %s", q)
	}
}

func TestPermissionAnsweredOnAnotherHostLeavesTheQueue(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.orch.remotePoll = time.Millisecond
	lead := createChild(t, mgr, "", "Lead")
	startLead(t, mgr, sp, lead.ID)
	host := &farHost{}
	working := protocol.SessionSnapshot{ID: "se-far", Title: "Far", Status: protocol.SessionStatusRunning}
	asking := working
	asking.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "perm-1", ToolName: "Bash"}}
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{TimedOut: true, Session: asking}, nil
	})
	mgr.SetRemoteSessions(host)
	openSwarm(t, mgr, lead.ID, map[string]SwarmWorker{"Far": {Branch: "kaji/far", Remote: &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far", Title: "Far"}}}, "Far")
	waitFor(t, "the notice", func() bool { return strings.Contains(queueText(mgr, lead.ID), "perm-1") })
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{TimedOut: true, Session: working}, nil
	})
	waitFor(t, "an empty queue", func() bool { return queueText(mgr, lead.ID) == "" })
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{}, errors.New(`session "se-far" not found`)
	})
	waitDone(t, mgr, lead.ID, protocol.SessionRef("kaji-far", "se-far"))
}
