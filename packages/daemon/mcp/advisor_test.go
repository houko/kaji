//go:build !js

package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/profiles"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAskAdvisorTool(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	if _, err := srv.deps.Profiles.SaveProfile(protocol.AgentProfile{ID: profiles.AdvisorID, Name: "Advisor", Provider: "gone", Mode: protocol.AgentModeDefault}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(srv.ToolNames(""), "ask_advisor") {
		t.Fatal("ask_advisor is offered to a client that is not an agent")
	}
	caller, err := am.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Advisor   agentSummary `json:"advisor"`
		Continued bool         `json:"continued"`
		Guidance  string       `json:"guidance"`
		Warning   string       `json:"warning"`
	}
	call(t, connect(t, srv, caller.ID), "ask_advisor", map[string]any{"question": "Is the approach sound?"}, &res)
	if res.Advisor.Provider != "demo" || res.Advisor.ParentAgentID != caller.ID || res.Continued || res.Guidance == "" || !strings.Contains(res.Warning, "gone") {
		t.Fatalf("ask_advisor = %+v", res)
	}
	if slices.Contains(srv.ToolNames(res.Advisor.AgentID), "ask_advisor") {
		t.Fatal("ask_advisor is offered to an advisor")
	}
	waitSettled(t, am, res.Advisor.AgentID)
	waitSettled(t, am, caller.ID)
}
