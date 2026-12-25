//go:build !js

package mcp

import (
	"context"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRegenerateTitleTool(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	am.SetTitleGenerator(func(context.Context, session.TitleRequest) (string, error) { return "Generated session title", nil })
	caller, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Named by the user"}, Prompt: "Summarize the logs"})
	if err != nil {
		t.Fatal(err)
	}
	waitSettled(t, am, caller.ID)
	cs := connect(t, srv, caller.ID)

	// Without IDs a session regenerates its own title; a user title needs force.
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "regenerate_title", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].(*sdkmcp.TextContent).Text, "set by the user") {
		t.Fatalf("regenerate a user title without force: %+v", res.Content)
	}
	var out struct {
		SessionID   string               `json:"sessionId"`
		WorkspaceID string               `json:"workspaceId"`
		Title       string               `json:"title"`
		TitleSource protocol.TitleSource `json:"titleSource"`
	}
	call(t, cs, "regenerate_title", map[string]any{"force": true}, &out)
	if out.SessionID != caller.ID || out.Title != "Generated session title" || out.TitleSource != protocol.TitleSourceAuto {
		t.Fatalf("regenerate own title = %+v", out)
	}

	call(t, cs, "regenerate_title", map[string]any{"workspaceId": "ws-1"}, &out)
	if out.WorkspaceID != "ws-1" || out.Title != "Generated title" {
		t.Fatalf("regenerate workspace title = %+v", out)
	}
}

// update_session names the session for the user, so generation no longer replaces the title.
func TestUpdateSessionToolSetsUserTitle(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	target, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, "")
	call(t, cs, "update_session", map[string]any{"sessionId": target.ID, "title": "Log summarizer"}, nil)
	if snap, _ := am.Get(target.ID); snap.Title != "Log summarizer" || snap.TitleSource != protocol.TitleSourceUser {
		t.Fatalf("update_session title = %q (%s)", snap.Title, snap.TitleSource)
	}
}

// A supervised client may regenerate session titles but not workspace titles, which need workspace.manage like rename_workspace.
func TestRegenerateTitleWorkspaceNeedsManage(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	am.SetTitleGenerator(func(context.Context, session.TitleRequest) (string, error) { return "Generated session title", nil })
	target, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Summarize the logs"})
	if err != nil {
		t.Fatal(err)
	}
	waitSettled(t, am, target.ID)
	supervised := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))
	if msg := callErr(t, supervised, "regenerate_title", map[string]any{"workspaceId": "ws-1", "force": true}); !strings.Contains(msg, "permission denied") {
		t.Fatalf("supervised workspace regenerate = %q, want permission denied", msg)
	}
	var out struct {
		Title string `json:"title"`
	}
	call(t, supervised, "regenerate_title", map[string]any{"sessionId": target.ID}, &out)
	if out.Title != "Generated session title" {
		t.Fatalf("supervised session regenerate = %+v", out)
	}
	full := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))
	call(t, full, "regenerate_title", map[string]any{"workspaceId": "ws-1"}, &out)
	if out.Title != "Generated title" {
		t.Fatalf("full workspace regenerate = %+v", out)
	}
}
