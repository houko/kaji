//go:build !js

package mcp

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSetWorkspaceSnoozeTool(t *testing.T) {
	srv, am, ops := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	if _, err := srv.st.SaveWorkspace(protocol.Workspace{ID: "ws-1", Title: "Inbox", Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, lead.ID)

	wake := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	var ws protocol.Workspace
	call(t, cs, "set_workspace_snooze", map[string]any{"until": wake.Format(time.RFC3339)}, &ws)
	if len(ops.snoozes) != 1 || ops.snoozes[0].WorkspaceID != "ws-1" || ops.snoozes[0].Until == nil || !ops.snoozes[0].Until.Equal(wake) {
		t.Fatalf("snooze request: %+v", ops.snoozes)
	}
	call(t, cs, "set_workspace_snooze", map[string]any{"workspaceId": "ws-1", "indefinite": true}, nil)
	if len(ops.snoozes) != 2 || !ops.snoozes[1].Indefinite {
		t.Fatalf("indefinite snooze: %+v", ops.snoozes)
	}
}
