//go:build !js

package mcp

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLabelAndMuteTools(t *testing.T) {
	srv, am, ops := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	if _, err := srv.st.SaveWorkspace(protocol.Workspace{ID: "ws-1", Title: "Labels", Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.st.SaveLabel(protocol.WorkspaceLabel{ID: "lbl-1", Name: "backend", Color: "sky"}); err != nil {
		t.Fatal(err)
	}
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, lead.ID)

	var labels []protocol.WorkspaceLabel
	call(t, cs, "list_labels", map[string]any{}, &labels)
	if len(labels) != 1 || labels[0].Name != "backend" {
		t.Fatalf("list_labels: %+v", labels)
	}

	// Without a workspace ID the tool labels the caller's own workspace.
	call(t, cs, "set_workspace_labels", map[string]any{"add": []string{"Urgent"}, "remove": []string{"wip"}}, nil)
	if len(ops.labels) != 1 || ops.labels[0].WorkspaceID != "ws-1" || ops.labels[0].Add[0] != "Urgent" || ops.labels[0].Remove[0] != "wip" {
		t.Fatalf("label request: %+v", ops.labels)
	}

	end := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	call(t, cs, "set_workspace_mute", map[string]any{"muted": true, "until": end.Format(time.RFC3339)}, nil)
	if len(ops.mutes) != 1 || !ops.mutes[0].Muted || ops.mutes[0].Until == nil || !ops.mutes[0].Until.Equal(end) {
		t.Fatalf("mute request: %+v", ops.mutes)
	}
	call(t, cs, "set_workspace_mute", map[string]any{"workspaceId": "ws-1", "muted": false}, nil)
	if len(ops.mutes) != 2 || ops.mutes[1].Muted {
		t.Fatalf("unmute request: %+v", ops.mutes)
	}
}
