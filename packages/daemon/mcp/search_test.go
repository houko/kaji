//go:build !js

package mcp

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSearchToolsForOutsidePrincipal(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	read := presetPrincipal(t, protocol.MCPClientRead)
	names := srv.PrincipalToolNames(read)
	for _, want := range []string{"search_chats", "find_sessions"} {
		if !slices.Contains(names, want) {
			t.Fatalf("read preset lacks %s: %v", want, names)
		}
	}
	// Two sessions in different workspaces each run a demo turn, which edits main.go.
	ids := map[string]string{}
	for _, ws := range []string{"ws-a", "ws-b"} {
		a, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: ws, Cwd: t.TempDir(), Prompt: "review the greeting in " + ws, Config: protocol.SessionConfig{Provider: "demo", Title: "Session " + ws}})
		if err != nil {
			t.Fatal(err)
		}
		waitSettled(t, am, a.ID)
		ids[ws] = a.ID
	}
	cs := connectPrincipal(t, srv, read)

	var found protocol.FindSessionsResponse
	call(t, cs, "find_sessions", map[string]any{"path": "main.go"}, &found)
	if len(found.Rows) != 2 || found.Rows[0].Source != protocol.SessionFileSourceTool || found.Rows[0].Path != "main.go" {
		t.Fatalf("find_sessions: %+v", found.Rows)
	}
	if callErr(t, cs, "find_sessions", map[string]any{"path": " "}) == "" {
		t.Fatal("find_sessions without a path should explain the failure")
	}

	var res protocol.SearchSessionsResponse
	call(t, cs, "search_chats", map[string]any{"query": "greeting", "workspace_id": "ws-a"}, &res)
	if len(res.Matches) == 0 {
		t.Fatalf("search_chats in ws-a found nothing")
	}
	for _, m := range res.Matches {
		if m.SessionID != ids["ws-a"] {
			t.Fatalf("a workspace-scoped search returned another workspace's session: %+v", m)
		}
	}
	// A workspace: field cannot widen the scope the caller asked for.
	res = protocol.SearchSessionsResponse{}
	call(t, cs, "search_chats", map[string]any{"query": "greeting workspace:ws-b", "workspace_id": "ws-a"}, &res)
	if len(res.Matches) != 0 {
		t.Fatalf("fields must only narrow the scope: %+v", res.Matches)
	}
	res = protocol.SearchSessionsResponse{}
	call(t, cs, "search_chats", map[string]any{"query": "file:main.go", "limit": 1}, &res)
	if len(res.Matches) != 1 || !res.HasMore || res.Matches[0].MatchKind != protocol.SearchKindFile {
		t.Fatalf("file search page: %+v", res)
	}
	res = protocol.SearchSessionsResponse{}
	call(t, cs, "search_chats", map[string]any{"query": "file:main.go", "limit": 1, "offset": 1}, &res)
	if len(res.Matches) != 1 || res.HasMore {
		t.Fatalf("file search second page: %+v", res)
	}
}
