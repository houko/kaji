//go:build !js

package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCreateAgentFromProfile(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	prompt := "Fix the smallest thing. " + strings.Repeat("Then check it again. ", 40)
	if _, err := srv.deps.Profiles.SaveProfile(protocol.AgentProfile{
		Name: "Fixer", Provider: "demo", Model: "kaji-fast", Mode: protocol.AgentModeFullAccess, SystemPrompt: prompt,
		McpServers: map[string]protocol.McpServerConfig{"docs": {Type: "http", URL: "https://docs.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer profile-secret"}}},
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()

	// The list shows what to choose by, not the whole prompt or the credentials of MCP servers.
	owner := connect(t, srv, "")
	var list []profileSummary
	call(t, owner, "list_profiles", map[string]any{}, &list)
	raw, _ := json.Marshal(list)
	if !strings.Contains(string(raw), "Fix the smallest thing.") || strings.Contains(string(raw), strings.TrimSpace(prompt)) || strings.Contains(string(raw), "profile-secret") || !strings.Contains(string(raw), `"mcpServers":["docs"]`) {
		t.Fatalf("list_profiles = %s", raw)
	}

	var created agentSummary
	call(t, owner, "create_agent", map[string]any{"profile": "fixer", "cwd": dir}, &created)
	if created.Profile != "Fixer" || created.Provider != "demo" || created.Model != "kaji-fast" || created.Mode != protocol.AgentModeFullAccess {
		t.Fatalf("agent from the profile = %+v", created)
	}
	if msg := callErr(t, owner, "create_agent", map[string]any{"profile": "fixr", "cwd": dir}); !strings.Contains(msg, "Fixer") || !strings.Contains(msg, "Architect") {
		t.Fatalf("an unknown profile must name the available ones: %s", msg)
	}

	// Neither an outside client nor an agent gets more authority through a profile than it has.
	supervised := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))
	call(t, supervised, "create_agent", map[string]any{"profile": "Fixer", "cwd": dir}, &created)
	if created.Mode != protocol.AgentModeDefault {
		t.Fatalf("a supervised client started an agent in %s", created.Mode)
	}
	parent, err := am.Create(protocol.CreateAgentRequest{Cwd: dir, Config: protocol.AgentConfig{Provider: "demo", Mode: protocol.AgentModePlan}})
	if err != nil {
		t.Fatal(err)
	}
	call(t, connect(t, srv, parent.ID), "create_agent", map[string]any{"profile": "Fixer"}, &created)
	if created.Mode != protocol.AgentModePlan || created.ParentAgentID != parent.ID {
		t.Fatalf("a planning agent started %+v", created)
	}
	// A lower mode of the profile stays.
	if _, err := srv.deps.Profiles.SaveProfile(protocol.AgentProfile{Name: "Planner", Provider: "demo", Mode: protocol.AgentModePlan}); err != nil {
		t.Fatal(err)
	}
	call(t, supervised, "create_agent", map[string]any{"profile": "Planner", "cwd": dir}, &created)
	if created.Mode != protocol.AgentModePlan {
		t.Fatalf("the profile's plan mode became %s", created.Mode)
	}
}
