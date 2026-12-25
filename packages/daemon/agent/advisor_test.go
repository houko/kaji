//go:build !js

package agent

import (
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/profiles"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func askAdvisor(t *testing.T, mgr *Manager, callerID, question string) AdvisorConsultation {
	t.Helper()
	res, err := mgr.AskAdvisor(callerID, question)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func newAdvisedAgent(t *testing.T, mgr *Manager, prompt string) protocol.AgentSnapshot {
	t.Helper()
	a, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Prompt: prompt, Config: protocol.AgentConfig{Provider: "scripted", Model: "small", Mode: protocol.AgentModeFullAccess, ThinkingOption: "low"}})
	if err != nil {
		t.Fatal(err)
	}
	return waitSettled(t, mgr, a.ID)
}

func TestAskAdvisorKeepsOneAdvisorPerAgent(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	saveProfile(t, mgr, protocol.AgentProfile{ID: profiles.AdvisorID, Name: "Advisor", Provider: "scripted", Model: "large", ThinkingOption: "high", SystemPrompt: "Advise."})
	caller := newAdvisedAgent(t, mgr, "Refactor the lexer")

	first := askAdvisor(t, mgr, caller.ID, "Split the lexer?")
	a := first.Advisor
	if first.Continued || first.UnreadyProvider != "" || a.ParentAgentID != caller.ID || a.Cwd != caller.Cwd || a.Model != "large" || a.ThinkingOption != "high" || a.Mode != protocol.AgentModePlan || !IsAdvisor(a) {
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
	if last := calls[len(calls)-1].Prompt; len(calls) != 2 || !strings.Contains(last, "<agent-response>") || !strings.Contains(last, a.ID) {
		t.Fatalf("the caller got %d turns, the last with %q", len(calls), last)
	}

	if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: caller.ID, Text: "Now the parser"}); err != nil {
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

	if _, err := mgr.AskAdvisor(a.ID, "Who advises you?"); err == nil {
		t.Fatal("an advisor got an advisor")
	}
	if _, err := mgr.AskAdvisor(caller.ID, "  "); err == nil {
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
	saveProfile(t, mgr, protocol.AgentProfile{ID: profiles.AdvisorID, Name: "Advisor", Provider: "scripted"})
	caller := newAdvisedAgent(t, mgr, "Refactor the lexer")
	var wg sync.WaitGroup
	for _, q := range []string{"One?", "Two?", "Three?"} {
		wg.Go(func() {
			if _, err := mgr.AskAdvisor(caller.ID, q); err != nil {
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

func TestAskAdvisorWithoutItsProviderRunsTheCallersModel(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	saveProfile(t, mgr, protocol.AgentProfile{ID: profiles.AdvisorID, Name: "Advisor", Provider: "missing", Model: "large", Mode: protocol.AgentModePlan, ThinkingOption: "high"})
	caller := newAdvisedAgent(t, mgr, "Refactor the lexer")
	res := askAdvisor(t, mgr, caller.ID, "Split it?")
	if a := res.Advisor; res.UnreadyProvider != "missing" || a.Provider != "scripted" || a.Model != "small" || a.ThinkingOption != "low" || a.Mode != protocol.AgentModePlan {
		t.Fatalf("consultation %+v", res)
	}
	waitSettled(t, mgr, res.Advisor.ID)
}
