//go:build !js

package session

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startWorker creates a child of parentID that works until its gate is released and whose end the parent hears about.
func startWorker(t *testing.T, mgr *Manager, sp *scriptedProvider, parentID, title string) string {
	t.Helper()
	child := createChild(t, mgr, parentID, title)
	sp.gate(child.ID)
	if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "work on " + title, SourceSessionID: parentID, NotifyOnFinish: true}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, child.ID)
	return child.ID
}

func waitDone(t *testing.T, mgr *Manager, parentID, childID string) {
	t.Helper()
	waitFor(t, "the end of "+childID+" to be recorded", func() bool {
		return !slices.ContainsFunc(mgr.subsForChild(childID), func(s store.FinishSubscription) bool { return s.CallerSessionID == parentID })
	})
}

func TestGatheredSessionsReportOnce(t *testing.T) {
	mgr, sp, st := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	a, b := startWorker(t, mgr, sp, lead.ID, "Alpha"), startWorker(t, mgr, sp, lead.ID, "Beta")
	idle := createChild(t, mgr, lead.ID, "Gamma")

	for _, bad := range [][]string{{a}, {a, a}, {a, lead.ID}, {a, "nobody"}} {
		if _, err := mgr.GatherFinish(lead.ID, bad); err == nil {
			t.Fatalf("gathered %v", bad)
		}
	}
	waiting, err := mgr.GatherFinish(lead.ID, []string{a, b, idle.ID})
	if err != nil || !slices.Equal(waiting, []string{a, b}) {
		t.Fatalf("waiting for %v %v", waiting, err)
	}
	sp.release(a)
	waitSettled(t, mgr, a)
	waitDone(t, mgr, lead.ID, a)
	if got := sp.requestsFor(lead.ID); len(got) != 0 {
		t.Fatalf("the lead was woken before all were done: %q", got[0].Prompt)
	}

	// The group survives a restart of the daemon with one child still to come.
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(sp)
	again, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	if subs := again.subsForChild(b); len(subs) != 1 || subs[0].GroupID == "" {
		t.Fatalf("restored: %+v", subs)
	}

	sp.release(b)
	waitFor(t, "the gathered message", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	waitSettled(t, mgr, lead.ID)
	got := sp.requestsFor(lead.ID)[0].Prompt
	for _, want := range []string{"All 3 sessions", "done: work on Alpha", "done: work on Beta", "(Gamma) has had no work yet"} {
		if !strings.Contains(got, want) {
			t.Fatalf("message lacks %q: %s", want, got)
		}
	}
	if subs := mgr.FinishSubscriptions(lead.ID); len(subs) != 0 {
		t.Fatalf("subscriptions left: %+v", subs)
	}
	if saved, err := st.ListFinishSubscriptions(); err != nil || len(saved) != 0 {
		t.Fatalf("saved subscriptions left: %+v %v", saved, err)
	}
}

func TestGatherTellsErrorsAtOnce(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	a, b := startWorker(t, mgr, sp, lead.ID, "Alpha"), startWorker(t, mgr, sp, lead.ID, "Beta")
	if _, err := mgr.GatherFinish(lead.ID, []string{a, b}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Abort(a); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the early message", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	waitSettled(t, mgr, lead.ID)
	if got := sp.requestsFor(lead.ID)[0].Prompt; !strings.Contains(got, "(Alpha) was canceled") {
		t.Fatalf("early message: %s", got)
	}

	// New work for the canceled child makes the group wait for it again.
	sp.gate(a)
	if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: a, Text: "try again", SourceSessionID: lead.ID, NotifyOnFinish: true}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, a)
	sp.release(b)
	waitSettled(t, mgr, b)
	waitDone(t, mgr, lead.ID, b)
	if got := sp.requestsFor(lead.ID); len(got) != 1 {
		t.Fatalf("the lead was woken before the retry ended: %s", got[1].Prompt)
	}
	sp.release(a)
	waitFor(t, "the gathered message", func() bool { return len(sp.requestsFor(lead.ID)) == 2 })
	if got := sp.requestsFor(lead.ID)[1].Prompt; !strings.Contains(got, "done: try again") || !strings.Contains(got, "done: work on Beta") {
		t.Fatalf("gathered message: %s", got)
	}
}

func TestGatherCountsAClosedSessionAsDone(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	a, b := startWorker(t, mgr, sp, lead.ID, "Alpha"), startWorker(t, mgr, sp, lead.ID, "Beta")
	if _, err := mgr.GatherFinish(lead.ID, []string{a, b}); err != nil {
		t.Fatal(err)
	}
	sp.release(a)
	waitSettled(t, mgr, a)
	waitDone(t, mgr, lead.ID, a)
	if err := mgr.Delete(b); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the gathered message", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	if got := sp.requestsFor(lead.ID)[0].Prompt; !strings.Contains(got, "(Beta) was closed") {
		t.Fatalf("gathered message: %s", got)
	}
}

// A session created with a message at its end, but without a prompt, has nothing to end.
func TestGatherDoesNotWaitForAnSessionWithoutWork(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	a := startWorker(t, mgr, sp, lead.ID, "Alpha")
	idle := createChild(t, mgr, lead.ID, "Beta")
	mgr.SubscribeFinish(lead.ID, idle.ID)
	waiting, err := mgr.GatherFinish(lead.ID, []string{a, idle.ID})
	if err != nil || !slices.Equal(waiting, []string{a}) {
		t.Fatalf("waiting for %v %v", waiting, err)
	}
	sp.release(a)
	waitFor(t, "the gathered message", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	if got := sp.requestsFor(lead.ID)[0].Prompt; !strings.Contains(got, "(Beta) has had no work yet") || !strings.Contains(got, "done: work on Alpha") {
		t.Fatalf("gathered message: %s", got)
	}
}

func TestGatherOfSessionsThatEndedInAnEarlierGroup(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	a, b, c := startWorker(t, mgr, sp, lead.ID, "Alpha"), startWorker(t, mgr, sp, lead.ID, "Beta"), startWorker(t, mgr, sp, lead.ID, "Gamma")
	if _, err := mgr.GatherFinish(lead.ID, []string{a, b, c}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a, b} {
		sp.release(id)
		waitSettled(t, mgr, id)
		waitDone(t, mgr, lead.ID, id)
	}
	if waiting, err := mgr.GatherFinish(lead.ID, []string{a, b}); err != nil || len(waiting) != 0 {
		t.Fatalf("waiting for %v %v", waiting, err)
	}
	waitFor(t, "the message about the first two", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	sp.release(c)
	waitFor(t, "the message about the third", func() bool { return len(sp.requestsFor(lead.ID)) == 2 })
}
