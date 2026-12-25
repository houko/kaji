//go:build !js

package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A lead session gives its subagent a budget through create_session and may change its limits, but a subagent cannot lift its own budget or touch its lead's limits.
func TestSetSessionLimitsOnlyForDescendants(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	if slices.Contains(srv.ToolNames(""), "set_session_limits") {
		t.Fatal("set_session_limits is offered to a client that is not a session")
	}
	lead, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	leadCS := connect(t, srv, lead.ID)
	var child sessionSummary
	call(t, leadCS, "create_session", map[string]any{"provider": "demo", "title": "Child", "budget": map[string]any{"turns": 3, "costUsd": 2}}, &child)
	if child.Limits == nil || child.Limits.Budget == nil || child.Limits.Budget.Turns != 3 || child.Limits.Budget.CostUSD != 2 {
		t.Fatalf("child limits = %+v", child.Limits)
	}

	childCS := connect(t, srv, child.SessionID)
	if msg := callErr(t, childCS, "set_session_limits", map[string]any{"sessionId": child.SessionID, "budget": map[string]any{"turns": 100}}); !strings.Contains(msg, "can only change the limits of sessions it created") {
		t.Fatalf("child raising its own budget: %q", msg)
	}
	if msg := callErr(t, childCS, "set_session_limits", map[string]any{"sessionId": lead.ID, "maxCostUsd": 1000}); !strings.Contains(msg, "can only change the limits of sessions it created") {
		t.Fatalf("child changing its lead: %q", msg)
	}

	var raised sessionSummary
	call(t, leadCS, "set_session_limits", map[string]any{"sessionId": child.SessionID, "budget": map[string]any{"turns": 10}, "turnMaxMinutes": 20}, &raised)
	l := raised.Limits
	if l == nil || l.Budget.Turns != 10 || l.Budget.CostUSD != 0 || l.TurnMaxMinutes == nil || *l.TurnMaxMinutes != 20 {
		t.Fatalf("raised limits = %+v", l)
	}
}
