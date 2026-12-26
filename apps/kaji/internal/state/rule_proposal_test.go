package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRuleProposalWaitsForTheSessionToRest(t *testing.T) {
	a := protocol.SessionSnapshot{ID: "a", WorkspaceID: "ws", RuleProposals: []protocol.RuleProposal{{ID: "rule-1"}, {ID: "rule-2"}}}
	if cards := slotCards("ws", "a", []protocol.SessionSnapshot{a}, nil, ""); len(cards) != 1 || cards[0].Kind != SlotRuleProposal || cards[0].Key != "rule:rule-1" {
		t.Fatalf("cards at rest = %+v", cards)
	}
	a.ActiveTurnID = "turn-1"
	if cards := slotCards("ws", "a", []protocol.SessionSnapshot{a}, nil, ""); len(cards) != 0 {
		t.Fatalf("cards during a turn = %+v", cards)
	}
}

func TestAdoptedRuleProposalReachesLaterSessions(t *testing.T) {
	s := dispatchHome(t, mapBackend{}).app
	s.initTaskRecords()
	p := s.ProposedRule(&protocol.SessionSnapshot{ID: "one", ProjectID: "a"}, protocol.RuleProposal{ID: "rule-1", Text: "Run make generate first.", Reason: "The tests need it."})
	if p.Scope != "project" || p.Project != "a" {
		t.Fatalf("suggestion = %+v", p)
	}
	if !s.SaveSuggestion(p) || len(s.taskRules("a")) != 0 {
		t.Fatal("a rule applied before it was adopted")
	}
	if !s.ReviewSuggestion(p.Source, true) {
		t.Fatal("not adopted")
	}
	if got := s.taskRules("a"); len(got) != 1 || got[0].Body != "Run make generate first." || len(s.taskRules("b")) != 0 {
		t.Fatalf("rules of the project = %+v", got)
	}
	if p := s.ProposedRule(&protocol.SessionSnapshot{ID: "two"}, protocol.RuleProposal{ID: "rule-2"}); p.Scope != "host" {
		t.Fatalf("a session without a project proposes for %q", p.Scope)
	}
}
