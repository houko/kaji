//go:build !js

package mcp

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceStatusTools(t *testing.T) {
	srv, am, ops := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	if _, err := srv.st.SaveProject(protocol.Project{ID: "proj-1", Name: "app", Path: dir}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []protocol.Workspace{
		{ID: "ws-lead", ProjectID: "proj-1", Title: "Lead", Cwd: dir, Comment: "Coordinating the auth fix", CreatedBy: protocol.ProvenanceUser},
		{ID: "ws-worker", ProjectID: "proj-1", Title: "Worker", Cwd: dir, ParentWorkspaceID: "ws-lead", Comment: "Testing the credential chain"},
	} {
		if _, err := srv.st.SaveWorkspace(w); err != nil {
			t.Fatal(err)
		}
	}
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-lead", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, lead.ID)

	var cur currentWorkspaceResult
	call(t, cs, "get_current_workspace", map[string]any{}, &cur)
	if cur.Workspace.ID != "ws-lead" || cur.Workspace.Comment != "Coordinating the auth fix" || cur.Provenance != protocol.ProvenanceUser {
		t.Fatalf("current workspace: %+v", cur)
	}
	if len(cur.Children) != 1 || cur.Children[0].ID != "ws-worker" || cur.Children[0].Comment != "Testing the credential chain" || cur.Parent != nil {
		t.Fatalf("lineage: parent %+v children %+v", cur.Parent, cur.Children)
	}

	call(t, cs, "set_workspace_status", map[string]any{"comment": "Fix merged; verifying", "boardStatus": "in_review"}, nil)
	if len(ops.statuses) != 1 {
		t.Fatalf("status requests: %+v", ops.statuses)
	}
	got := ops.statuses[0]
	if got.WorkspaceID != "ws-lead" || got.Comment == nil || *got.Comment != "Fix merged; verifying" || got.BoardStatus == nil || *got.BoardStatus != protocol.BoardInReview {
		t.Fatalf("status request: %+v", got)
	}
	call(t, cs, "set_workspace_status", map[string]any{"workspaceId": "ws-worker", "boardStatus": "done"}, nil)
	if got := ops.statuses[1]; got.WorkspaceID != "ws-worker" || got.Comment != nil {
		t.Fatalf("board-only request must leave the comment alone: %+v", got)
	}

	// A workspace the session creates in its own project nests under its workspace unless it asks for the top level.
	call(t, cs, "create_workspace", map[string]any{"createWorktree": true, "branchName": "feat/worker-2"}, nil)
	call(t, cs, "create_workspace", map[string]any{"topLevel": true}, nil)
	call(t, cs, "create_workspace", map[string]any{"cwd": t.TempDir()}, nil)
	if len(ops.created) != 3 {
		t.Fatalf("create requests: %+v", ops.created)
	}
	nested, top, elsewhere := ops.created[0], ops.created[1], ops.created[2]
	if nested.ParentWorkspaceID != "ws-lead" || nested.ProjectID != "proj-1" || nested.CreatedBy != protocol.ProvenanceMCPSession || nested.CallerSessionID != lead.ID {
		t.Fatalf("nested create: %+v", nested)
	}
	if top.ParentWorkspaceID != "" || elsewhere.ParentWorkspaceID != "" {
		t.Fatalf("top-level %q, other project %q", top.ParentWorkspaceID, elsewhere.ParentWorkspaceID)
	}
}
