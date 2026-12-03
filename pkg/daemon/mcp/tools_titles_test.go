//go:build !js

package mcp

import (
	"context"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm/kaji/pkg/daemon/agent"
	"github.com/yldm/kaji/pkg/protocol"
)

func TestRegenerateTitleTool(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	am.SetTitleGenerator(func(context.Context, agent.TitleRequest) (string, error) { return "Generated agent title", nil })
	caller, err := am.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo", Title: "Named by the user"}, Prompt: "Summarize the logs"})
	if err != nil {
		t.Fatal(err)
	}
	waitSettled(t, am, caller.ID)
	cs := connect(t, srv, caller.ID)

	// Without IDs an agent regenerates its own title; a user title needs force.
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "regenerate_title", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].(*sdkmcp.TextContent).Text, "set by the user") {
		t.Fatalf("regenerate a user title without force: %+v", res.Content)
	}
	var out struct {
		AgentID     string               `json:"agentId"`
		WorkspaceID string               `json:"workspaceId"`
		Title       string               `json:"title"`
		TitleSource protocol.TitleSource `json:"titleSource"`
	}
	call(t, cs, "regenerate_title", map[string]any{"force": true}, &out)
	if out.AgentID != caller.ID || out.Title != "Generated agent title" || out.TitleSource != protocol.TitleSourceAuto {
		t.Fatalf("regenerate own title = %+v", out)
	}

	call(t, cs, "regenerate_title", map[string]any{"workspaceId": "ws-1"}, &out)
	if out.WorkspaceID != "ws-1" || out.Title != "Generated title" {
		t.Fatalf("regenerate workspace title = %+v", out)
	}
}

// update_agent names the agent for the user, so generation no longer replaces the title.
func TestUpdateAgentToolSetsUserTitle(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	target, err := am.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, "")
	call(t, cs, "update_agent", map[string]any{"agentId": target.ID, "title": "Log summarizer"}, nil)
	if snap, _ := am.Get(target.ID); snap.Title != "Log summarizer" || snap.TitleSource != protocol.TitleSourceUser {
		t.Fatalf("update_agent title = %q (%s)", snap.Title, snap.TitleSource)
	}
}
