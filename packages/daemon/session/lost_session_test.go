//go:build !js

package session

import (
	"reflect"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var errLost = &providers.SessionLostError{Message: "No conversation found with session ID: native-1"}

const lostHistory = "Its previous session is no longer available"

func TestLostSessionGoesOnWithTheHistory(t *testing.T) {
	mgr, p := newRetryManager(t, 0, retryTry{say: "It was the cache."}, retryTry{err: errLost}, retryTry{say: "Done."}, retryTry{say: "You are welcome."})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "why is it slow"})
	sendAndWait(t, mgr, ag.ID, "then fix it")

	reqs := p.requests()
	if len(reqs) != 3 {
		t.Fatalf("%d tries, want the prompt sent once more", len(reqs))
	}
	again := reqs[2]
	if again.Resume != nil || again.TurnID != reqs[1].TurnID {
		t.Errorf("the second try resumed %+v as turn %s", again.Resume, again.TurnID)
	}
	for _, want := range []string{lostHistory, "why is it slow", "It was the cache."} {
		if !strings.Contains(again.Prompt, want) {
			t.Errorf("the prompt lacks %q: %q", want, again.Prompt)
		}
	}
	if !strings.HasSuffix(again.Prompt, "then fix it") || strings.Count(again.Prompt, "then fix it") != 1 {
		t.Errorf("the prompt must come once, after the history: %q", again.Prompt)
	}
	if _, rows := retryRows(t, mgr, ag.ID); !reflect.DeepEqual(rows, []string{"user_message", "assistant_message It was the cache.", "user_message", "compaction", "assistant_message Done."}) {
		t.Errorf("rows = %q", rows)
	}
	if c := compactionRows(activeRows(t, mgr, ag.ID)); len(c) != 1 || !c[0].Compaction.SessionLost || c[0].TurnID != again.TurnID {
		t.Errorf("the timeline must say that the session started over: %+v", c)
	}
	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusIdle || snap.LastError != "" || snap.Persistence == nil || snap.Labels[handoffPendingLabel] != "" {
		t.Errorf("session = %s, error %q, resumes %+v, labels %v", snap.Status, snap.LastError, snap.Persistence, snap.Labels)
	}

	sendAndWait(t, mgr, ag.ID, "thanks")
	if last := p.requests()[3]; last.Prompt != "thanks" || last.Resume == nil {
		t.Errorf("the next turn must go on in the new session: %q in %+v", last.Prompt, last.Resume)
	}
}

// The turn's own work is part of the history when the conversation is gone by the time a failed turn is tried again.
func TestSessionLostBetweenTwoTries(t *testing.T) {
	mgr, p := newRetryManager(t, 5, retryTry{say: "Half of it", err: errOverloaded}, retryTry{err: errLost}, retryTry{say: "Done."})
	createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "fix it"})
	reqs := p.requests()
	if len(reqs) != 3 {
		t.Fatalf("%d tries", len(reqs))
	}
	if got := reqs[2].Prompt; !strings.Contains(got, "fix it") || !strings.Contains(got, "Half of it") || !strings.HasSuffix(got, turnRetryPrompt) {
		t.Errorf("prompt = %q", got)
	}
}

// A turn that already did something is not run again, but the next one must not fail on the same lost session.
func TestSessionLostMidTurnStartsOverWithTheNextPrompt(t *testing.T) {
	mgr, p := newRetryManager(t, 5, retryTry{say: "Hm", err: errLost}, retryTry{say: "Done."})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "fix it"})
	if snap, _ := mgr.Get(ag.ID); snap.Status != protocol.SessionStatusError || snap.Persistence != nil || snap.Labels[handoffPendingLabel] == "" {
		t.Fatalf("session = %s, resumes %+v, labels %v", snap.Status, snap.Persistence, snap.Labels)
	}
	sendAndWait(t, mgr, ag.ID, "go on")
	reqs := p.requests()
	if last := reqs[len(reqs)-1]; len(reqs) != 2 || last.Resume != nil || !strings.Contains(last.Prompt, lostHistory) || !strings.Contains(last.Prompt, "fix it") || !strings.HasSuffix(last.Prompt, "go on") {
		t.Fatalf("requests = %+v", reqs)
	}
}

func TestCompactingALostSessionStartsOver(t *testing.T) {
	p := &overflowProvider{MockProvider: fastMock(), compactErr: errLost}
	mgr := newCompactionManager(t, p)
	ag := createSession(t, mgr, "overflow-test", "hello")
	waitSession(t, mgr, ag.ID, idleAfter(0))
	if _, err := mgr.Compact(protocol.SessionCompactRequest{SessionID: ag.ID}); err != nil {
		t.Fatal(err)
	}
	snap := waitSession(t, mgr, ag.ID, idleAfter(1))
	if snap.LastError != "" || snap.Persistence != nil {
		t.Fatalf("error %q, resumes %+v", snap.LastError, snap.Persistence)
	}
	rows := compactionRows(timelineRows(t, mgr, ag.ID))
	if len(rows) != 1 || rows[0].Compaction.Trigger != protocol.CompactionHandoff || !rows[0].Compaction.SessionLost || rows[0].Compaction.Error != "" {
		t.Fatalf("compaction rows = %+v", rows)
	}
	sendAndWait(t, mgr, ag.ID, "carry on")
	if got, _ := p.received(); !strings.Contains(got[len(got)-1], lostHistory) || !strings.HasSuffix(got[len(got)-1], "carry on") {
		t.Fatalf("prompts = %q", got)
	}
}
