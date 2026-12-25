//go:build !js

package session

import (
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/profiles"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func askAdvisor(t *testing.T, mgr *Manager, callerID, question string) AskedAdvisor {
	t.Helper()
	asked, skipped, err := mgr.AskAdvisors(callerID, question, nil)
	if err != nil || len(asked) != 1 || len(skipped) != 0 {
		t.Fatalf("asked %+v, skipped %+v: %v", asked, skipped, err)
	}
	return asked[0]
}

func newAdvisedSession(t *testing.T, mgr *Manager, prompt string) protocol.SessionSnapshot {
	t.Helper()
	a, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Prompt: prompt, Config: protocol.SessionConfig{Provider: "scripted", Model: "small", Mode: protocol.SessionModeFullAccess, ThinkingOption: "low"}})
	if err != nil {
		t.Fatal(err)
	}
	return waitSettled(t, mgr, a.ID)
}

func TestAskAdvisorKeepsOneAdvisorPerSession(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	saveProfile(t, mgr, protocol.SessionProfile{ID: profiles.AdvisorID, Name: "Advisor", Provider: "scripted", Model: "large", ThinkingOption: "high", SystemPrompt: "Advise.", Mode: protocol.SessionModeFullAccess})
	caller := newAdvisedSession(t, mgr, "Refactor the lexer")

	first := askAdvisor(t, mgr, caller.ID, "Split the lexer?")
	a := first.Advisor
	if first.Continued || first.UnreadyProvider != "" || a.ParentSessionID != caller.ID || a.Cwd != caller.Cwd || a.Model != "large" || a.ThinkingOption != "high" || a.Mode != protocol.SessionModePlan || !IsAdvisor(a) {
		t.Fatalf("first consultation %+v", first)
	}
	waitSettled(t, mgr, a.ID)
	reqs := sp.requestsFor(a.ID)
	if len(reqs) != 1 || !strings.Contains(reqs[0].Prompt, "[User] Refactor the lexer") || !strings.Contains(reqs[0].Prompt, "Split the lexer?") || !strings.HasPrefix(reqs[0].SystemPrompt, "Advise.") {
		t.Fatalf("first request %+v", reqs)
	}
	// The advice wakes the caller.
	waitFor(t, "the advice", func() bool { return len(sp.requestsFor(caller.ID)) == 2 })
	waitSettled(t, mgr, caller.ID)
	calls := sp.requestsFor(caller.ID)
	if last := calls[len(calls)-1].Prompt; len(calls) != 2 || !strings.Contains(last, "<session-response>") || !strings.Contains(last, a.ID) {
		t.Fatalf("the caller got %d turns, the last with %q", len(calls), last)
	}

	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: caller.ID, Text: "Now the parser"}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, caller.ID)
	second := askAdvisor(t, mgr, caller.ID, "And the parser?")
	if !second.Continued || second.Advisor.ID != a.ID {
		t.Fatalf("second consultation %+v", second)
	}
	waitSettled(t, mgr, a.ID)
	reqs = sp.requestsFor(a.ID)
	if p := reqs[len(reqs)-1].Prompt; !strings.Contains(p, "[User] Now the parser") || strings.Contains(p, "[User] Refactor the lexer") || !strings.Contains(p, "And the parser?") {
		t.Fatalf("a later question must bring only what is new:\n%s", p)
	}

	if _, _, err := mgr.AskAdvisors(a.ID, "Who advises you?", nil); err == nil {
		t.Fatal("an advisor got an advisor")
	}
	if _, _, err := mgr.AskAdvisors(caller.ID, "  ", nil); err == nil {
		t.Fatal("an empty question was sent")
	}
	waitSettled(t, mgr, caller.ID)
	if _, err := mgr.Archive(a.ID, true); err != nil {
		t.Fatal(err)
	}
	if third := askAdvisor(t, mgr, caller.ID, "Fresh eyes?"); third.Continued || third.Advisor.ID == a.ID {
		t.Fatalf("an archived advisor was asked again: %+v", third)
	}
}

func TestAskAdvisorTogetherStartsOneAdvisor(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	saveProfile(t, mgr, protocol.SessionProfile{ID: profiles.AdvisorID, Name: "Advisor", Provider: "scripted"})
	caller := newAdvisedSession(t, mgr, "Refactor the lexer")
	var wg sync.WaitGroup
	for _, q := range []string{"One?", "Two?", "Three?"} {
		wg.Go(func() {
			// A question that finds the advisor at work is refused, never sent to a second one.
			if _, _, err := mgr.AskAdvisors(caller.ID, q, nil); err != nil && !strings.Contains(err.Error(), "still works") {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	n := 0
	for _, a := range mgr.List("", true) {
		if IsAdvisor(a) {
			n++
			waitSettled(t, mgr, a.ID)
		}
	}
	if n != 1 {
		t.Fatalf("%d advisors, want 1", n)
	}
}

func TestAskSeveralAdvisorsBringsOneMessage(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	saveProfile(t, mgr, protocol.SessionProfile{ID: profiles.AdvisorID, Name: "Advisor", Provider: "scripted", Model: "claude-like"})
	saveProfile(t, mgr, protocol.SessionProfile{Name: "Second", Provider: "scripted", Model: "gpt-like"})
	saveProfile(t, mgr, protocol.SessionProfile{Name: "Third", Provider: "missing", Model: "gemini-like"})
	caller := newAdvisedSession(t, mgr, "Refactor the lexer")

	asked, skipped, err := mgr.AskAdvisors(caller.ID, "Split it?", []string{"Advisor", "second", "Third", "Second"})
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || asked[0].Advisor.Model != "claude-like" || asked[1].Advisor.Model != "gpt-like" || asked[1].Advisor.Title != "Second" || len(skipped) != 1 || skipped[0].Profile != "Third" || !strings.Contains(skipped[0].Reason, "missing") {
		t.Fatalf("asked %+v, skipped %+v", asked, skipped)
	}
	first, second := asked[0].Advisor.ID, asked[1].Advisor.ID
	answers := func(round int) string {
		t.Helper()
		waitFor(t, "the answers", func() bool { return len(sp.requestsFor(caller.ID)) > round })
		waitSettled(t, mgr, caller.ID)
		reqs := sp.requestsFor(caller.ID)
		if len(reqs) != round+1 {
			t.Fatalf("the caller ran %d turns, want %d", len(reqs), round+1)
		}
		return reqs[round].Prompt
	}
	if p := answers(1); strings.Count(p, "<session-response>") != 2 || !strings.Contains(p, first) || !strings.Contains(p, second) {
		t.Fatalf("the message lacks an answer:\n%s", p)
	}

	// A quick answer waits for the slow one, and an advisor at work takes no second question.
	sp.gate(second)
	if asked, _, err = mgr.AskAdvisors(caller.ID, "Which first?", []string{"Advisor", "Second"}); err != nil || len(asked) != 2 || !asked[0].Continued || asked[1].Advisor.ID != second {
		t.Fatalf("follow-up asked %+v: %v", asked, err)
	}
	waitSettled(t, mgr, first)
	if _, _, err := mgr.AskAdvisors(caller.ID, "Hello?", []string{"Second"}); err == nil || !strings.Contains(err.Error(), "still works") {
		t.Fatalf("a busy advisor was asked again: %v", err)
	}
	if n := len(sp.requestsFor(caller.ID)); n != 2 {
		t.Fatalf("the caller woke before every answer was in: %d turns", n)
	}
	sp.release(second)
	if p := answers(2); strings.Count(p, "<session-response>") != 2 {
		t.Fatalf("the message lacks an answer:\n%s", p)
	}

	if _, _, err := mgr.AskAdvisors(caller.ID, "Hm?", []string{"Nobody"}); err == nil || !strings.Contains(err.Error(), "Second") {
		t.Fatalf("an unknown profile must name the available ones: %v", err)
	}
}

func TestAskAdvisorWithoutItsProviderRunsTheCallersModel(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	saveProfile(t, mgr, protocol.SessionProfile{ID: profiles.AdvisorID, Name: "Advisor", Provider: "missing", Model: "large", Mode: protocol.SessionModePlan, ThinkingOption: "high"})
	caller := newAdvisedSession(t, mgr, "Refactor the lexer")
	res := askAdvisor(t, mgr, caller.ID, "Split it?")
	if a := res.Advisor; res.UnreadyProvider != "missing" || a.Provider != "scripted" || a.Model != "small" || a.ThinkingOption != "low" || a.Mode != protocol.SessionModePlan {
		t.Fatalf("consultation %+v", res)
	}
	waitSettled(t, mgr, res.Advisor.ID)
}
