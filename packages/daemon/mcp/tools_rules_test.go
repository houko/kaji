//go:build !js

package mcp

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A rule a session proposes waits on the session for the user and changes nothing by itself.
func TestProposeProjectRuleTool(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	caller, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Rules: []protocol.AppliedRule{{ID: "r-1", Scope: "project", Body: "Write English.", Version: 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, caller.ID)
	propose := func(rule, reason string) map[string]any { return map[string]any{"rule": rule, "reason": reason} }
	refused := func(name string, args map[string]any, want string) {
		t.Helper()
		if res := callTool(t, cs, "propose_project_rule", args); !res.IsError || !strings.Contains(resultText(res), want) {
			t.Errorf("%s: error %v, %q, want %q", name, res.IsError, resultText(res), want)
		}
	}

	var out struct {
		ProposalID string `json:"proposalId"`
	}
	call(t, cs, "propose_project_rule", propose(" Run make generate before the tests. ", "The tests failed until the code was generated."), &out)
	snap, _ := am.Get(caller.ID)
	if len(snap.RuleProposals) != 1 || snap.RuleProposals[0].ID != out.ProposalID || snap.RuleProposals[0].Text != "Run make generate before the tests." || snap.RuleProposals[0].CreatedAt.IsZero() {
		t.Fatalf("proposals = %+v, want %q", snap.RuleProposals, out.ProposalID)
	}
	if !slices.Equal(snap.Rules, caller.Rules) {
		t.Fatalf("a proposal changed the rules: %+v", snap.Rules)
	}

	refused("blank rule", propose("  ", "Because."), "needs its text")
	refused("blank reason", propose("Use tabs.", " "), "needs its text and a reason")
	refused("long rule", propose(strings.Repeat("a", protocol.MaxRuleProposalChars+1), "Because."), "longer than")
	refused("long reason", propose("Use tabs.", strings.Repeat("a", protocol.MaxRuleProposalReasonChars+1)), "longer than")
	refused("a rule in force", propose("write english.", "Because."), "a rule of yours already")
	refused("the same again", propose("run make generate before the tests.", "Because."), "waits for the user already")

	if snap, err = am.ResolveRuleProposal(caller.ID, out.ProposalID); err != nil || len(snap.RuleProposals) != 0 {
		t.Fatalf("resolved: %+v, %v", snap.RuleProposals, err)
	}
	if _, err := am.ResolveRuleProposal(caller.ID, out.ProposalID); err != nil {
		t.Fatalf("a second answer: %v", err)
	}
	refused("one the user has seen", propose("Run make  generate before the TESTS.", "Because."), "decided about this rule before")

	for i := range protocol.MaxRuleProposals {
		call(t, cs, "propose_project_rule", propose(fmt.Sprintf("Rule %d.", i), "Because."), nil)
	}
	refused("too many", propose("One more.", "Because."), "wait for the user already")

	if res := callTool(t, connect(t, srv, ""), "propose_project_rule", propose("Use tabs.", "Because.")); !res.IsError {
		t.Fatal("a client that is no session proposed a rule")
	}
}
