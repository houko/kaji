//go:build !js

package session

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// queueNotice puts a notice about sessionID into the queue of leadID, as the end of a turn does.
func queueNotice(t *testing.T, mgr *Manager, leadID, sessionID, title, event, text string) {
	t.Helper()
	if _, err := mgr.sendMessage(protocol.SendSessionMessageRequest{SessionID: leadID, Text: text}, &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindNotification, SessionID: sessionID, Title: title, Event: event}); err != nil {
		t.Fatal(err)
	}
}

func TestEndsQueuedTogetherCostOneTurn(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	startLead(t, mgr, sp, lead.ID)
	for _, title := range []string{"Alpha", "Beta"} {
		child := startWorker(t, mgr, sp, lead.ID, title)
		sp.release(child)
		waitDone(t, mgr, lead.ID, child)
	}
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: lead.ID, Text: "write the changelog"})
	child := startWorker(t, mgr, sp, lead.ID, "Gamma")
	sp.release(child)
	waitDone(t, mgr, lead.ID, child)
	sp.release(lead.ID)
	waitSettled(t, mgr, lead.ID)

	reqs := sp.requestsFor(lead.ID)
	if len(reqs) != 4 {
		t.Fatalf("the lead got %d turns, want its own, one about Alpha and Beta, the user's and one about Gamma", len(reqs))
	}
	if p := reqs[1].Prompt; !strings.Contains(p, "done: work on Alpha") || !strings.Contains(p, "done: work on Beta") || strings.Index(p, "Alpha") > strings.Index(p, "Beta") || strings.Count(p, "<kaji-message") != 1 {
		t.Fatalf("the message about both: %s", p)
	}
	if !strings.Contains(reqs[2].Prompt, "changelog") || !strings.Contains(reqs[3].Prompt, "done: work on Gamma") {
		t.Fatalf("then came %q and %q", reqs[2].Prompt, reqs[3].Prompt)
	}
	if rows := finishRows(t, mgr, lead.ID); len(rows) != 2 || rows[0].Item.Detail.Description != "Alpha, Beta" {
		t.Fatalf("rows: %+v", rows)
	}
}

func TestMergedNoticeIsNamedByWhatNeedsALook(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	startLead(t, mgr, sp, lead.ID)
	queueNotice(t, mgr, lead.ID, "se-a", "Alpha", protocol.SessionNotificationFinished, "Alpha is done")
	queueNotice(t, mgr, lead.ID, "se-b", "Beta", protocol.SessionNotificationErrored, "Beta failed")
	queueNotice(t, mgr, lead.ID, "se-c", "Gamma", protocol.SessionNotificationPermissionRequired, "Gamma asks")
	sp.release(lead.ID)
	waitSettled(t, mgr, lead.ID)
	rows := toolRows(t, mgr, lead.ID, "session_errored")
	if len(rows) != 1 || rows[0].Item.Detail.Description != "Beta" || rows[0].Item.Detail.SubAgentID != "se-b" || rows[0].Item.Detail.Output != "Alpha is done\n\nBeta failed\n\nGamma asks" {
		t.Fatalf("rows: %+v", rows)
	}
}

func TestLockMessageStaysApartFromNotices(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	startLead(t, mgr, sp, lead.ID)
	queueNotice(t, mgr, lead.ID, "se-a", "Alpha", protocol.SessionNotificationFinished, "Alpha is done")
	if err := mgr.NotifyLock(lead.ID, protocol.SessionNotificationLockGranted, "build", "The lock is yours"); err != nil {
		t.Fatal(err)
	}
	queueNotice(t, mgr, lead.ID, "se-b", "Beta", protocol.SessionNotificationFinished, "Beta is done")
	sp.release(lead.ID)
	waitSettled(t, mgr, lead.ID)
	if n := len(sp.requestsFor(lead.ID)); n != 4 {
		t.Fatalf("%d turns, want 4", n)
	}
}

func TestManyMergedNoticesShareTheLength(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	startLead(t, mgr, sp, lead.ID)
	for i := range 40 {
		queueNotice(t, mgr, lead.ID, fmt.Sprintf("se-%d", i), "Worker", protocol.SessionNotificationFinished, fmt.Sprintf("report %d. %s", i, strings.Repeat("x", finishNotificationMessageLimit)))
	}
	sp.release(lead.ID)
	waitSettled(t, mgr, lead.ID)
	reqs := sp.requestsFor(lead.ID)
	if len(reqs) != 2 {
		t.Fatalf("%d turns, want 2", len(reqs))
	}
	if p := reqs[1].Prompt; !strings.Contains(p, "report 39.") || len(p) > 14*finishNotificationMessageLimit {
		t.Fatalf("the message has %d characters", len(p))
	}
}

func TestNoticesHeldForARestartComeAsOne(t *testing.T) {
	mgr, sp, st := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	mgr.HoldTurns(true)
	queueNotice(t, mgr, lead.ID, "se-a", "Alpha", protocol.SessionNotificationFinished, "Alpha is done")
	queueNotice(t, mgr, lead.ID, "se-b", "Beta", protocol.SessionNotificationFinished, "Beta is done")
	next := crash(t, st, sp, nil)
	next.ResumeHeldTurns()
	waitFor(t, "the message", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	if waitSettled(t, next, lead.ID); len(sp.requestsFor(lead.ID)) != 1 {
		t.Fatal("the second notice took a turn of its own")
	}
}

// While a limit holds the session its queue stays as it was, so a notice can still be withdrawn, and raising the limit sends all of them at once.
func TestNoticesBehindALimitStayApartUntilItIsRaised(t *testing.T) {
	prov := &turnLimitProvider{}
	mgr := newLimitTestManager(t, prov, protocol.DaemonConfig{SessionMaxCostUSD: 1})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{})
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "cost:1.5 ask"})
	waitFor(t, "the request", func() bool { return len(mgr.PendingPermissions()) == 1 })
	queueNotice(t, mgr, ag.ID, "se-a", "Alpha", protocol.SessionNotificationFinished, "Alpha is done")
	queueNotice(t, mgr, ag.ID, "se-b", "Beta", protocol.SessionNotificationFinished, "Beta is done")
	allow(t, mgr, ag.ID, mgr.PendingPermissions()[0].Request.ID)
	waitTurnFinished(t, mgr, ag.ID)
	if snap, _ := mgr.Get(ag.ID); !slices.Equal(queuedTexts(snap), []string{"Alpha is done", "Beta is done"}) {
		t.Fatalf("queue: %q", queuedTexts(snap))
	}

	five := 5.0
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{SessionID: ag.ID, MaxCostUSD: &five}, ""); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, ag.ID)
	prov.mu.Lock()
	defer prov.mu.Unlock()
	if n := len(prov.prompts); n != 2 || !strings.HasPrefix(prov.prompts[1], "Alpha is done\n\nBeta is done\n\n<kaji-message") {
		t.Fatalf("prompts: %q", prov.prompts)
	}
}
