//go:build !js

package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCreateSessionFromProfile(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	prompt := "Fix the smallest thing. " + strings.Repeat("Then check it again. ", 40)
	if _, err := srv.deps.Profiles.SaveProfile(protocol.SessionProfile{
		Name: "Fixer", Provider: "demo", Model: "kaji-fast", Mode: protocol.SessionModeFullAccess, SystemPrompt: prompt,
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

	var created sessionSummary
	call(t, owner, "create_session", map[string]any{"profile": "fixer", "cwd": dir}, &created)
	if created.Profile != "Fixer" || created.Provider != "demo" || created.Model != "kaji-fast" || created.Mode != protocol.SessionModeFullAccess {
		t.Fatalf("session from the profile = %+v", created)
	}
	if msg := callErr(t, owner, "create_session", map[string]any{"profile": "fixr", "cwd": dir}); !strings.Contains(msg, "Fixer") || !strings.Contains(msg, "Architect") {
		t.Fatalf("an unknown profile must name the available ones: %s", msg)
	}

	// Neither an outside client nor a session gets more authority through a profile than it has.
	supervised := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))
	call(t, supervised, "create_session", map[string]any{"profile": "Fixer", "cwd": dir}, &created)
	if created.Mode != protocol.SessionModeDefault {
		t.Fatalf("a supervised client started a session in %s", created.Mode)
	}
	parent, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModePlan}})
	if err != nil {
		t.Fatal(err)
	}
	call(t, connect(t, srv, parent.ID), "create_session", map[string]any{"profile": "Fixer"}, &created)
	if created.Mode != protocol.SessionModePlan || created.ParentSessionID != parent.ID {
		t.Fatalf("a planning session started %+v", created)
	}
	// A lower mode of the profile stays.
	if _, err := srv.deps.Profiles.SaveProfile(protocol.SessionProfile{Name: "Planner", Provider: "demo", Mode: protocol.SessionModePlan}); err != nil {
		t.Fatal(err)
	}
	call(t, supervised, "create_session", map[string]any{"profile": "Planner", "cwd": dir}, &created)
	if created.Mode != protocol.SessionModePlan {
		t.Fatalf("the profile's plan mode became %s", created.Mode)
	}
}
