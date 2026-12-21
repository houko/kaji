//go:build !js

package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A lead agent gives its subagent a budget through create_agent and may change its limits, but a subagent cannot lift its own budget or touch its lead's limits.
func TestSetAgentLimitsOnlyForDescendants(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	if slices.Contains(srv.ToolNames(""), "set_agent_limits") {
		t.Fatal("set_agent_limits is offered to a client that is not an agent")
	}
	lead, err := am.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	leadCS := connect(t, srv, lead.ID)
	var child agentSummary
	call(t, leadCS, "create_agent", map[string]any{"provider": "demo", "title": "Child", "budget": map[string]any{"turns": 3, "costUsd": 2}}, &child)
	if child.Limits == nil || child.Limits.Budget == nil || child.Limits.Budget.Turns != 3 || child.Limits.Budget.CostUSD != 2 {
		t.Fatalf("child limits = %+v", child.Limits)
	}

	childCS := connect(t, srv, child.AgentID)
	if msg := callErr(t, childCS, "set_agent_limits", map[string]any{"agentId": child.AgentID, "budget": map[string]any{"turns": 100}}); !strings.Contains(msg, "can only change the limits of agents it created") {
		t.Fatalf("child raising its own budget: %q", msg)
	}
	if msg := callErr(t, childCS, "set_agent_limits", map[string]any{"agentId": lead.ID, "maxCostUsd": 1000}); !strings.Contains(msg, "can only change the limits of agents it created") {
		t.Fatalf("child changing its lead: %q", msg)
	}

	var raised agentSummary
	call(t, leadCS, "set_agent_limits", map[string]any{"agentId": child.AgentID, "budget": map[string]any{"turns": 10}, "turnMaxMinutes": 20}, &raised)
	l := raised.Limits
	if l == nil || l.Budget.Turns != 10 || l.Budget.CostUSD != 0 || l.TurnMaxMinutes == nil || *l.TurnMaxMinutes != 20 {
		t.Fatalf("raised limits = %+v", l)
	}
}
