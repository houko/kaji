//go:build !js

package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestValidateWorkspaceParent(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, w := range []protocol.Workspace{
		{ID: "root", ProjectID: "p1", Cwd: "/r"},
		{ID: "mid", ProjectID: "p1", Cwd: "/m", ParentWorkspaceID: "root"},
		{ID: "leaf", ProjectID: "p1", Cwd: "/l", ParentWorkspaceID: "mid"},
		{ID: "other", ProjectID: "p2", Cwd: "/o"},
		{ID: "gone", ProjectID: "p1", Cwd: "/g", Archived: true},
	} {
		if _, err := st.SaveWorkspace(w); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name, ws, parent, project, wantErr string
	}{
		{"new workspace under a leaf", "", "leaf", "p1", ""},
		{"move a leaf under the root", "leaf", "root", "p1", ""},
		{"self", "mid", "mid", "p1", "own descendant"},
		{"under its own descendant", "root", "leaf", "p1", "own descendant"},
		{"another project", "", "other", "p1", "another project"},
		{"archived parent", "", "gone", "p1", "archived"},
		{"missing parent", "", "nope", "p1", "not found"},
	}
	for _, tc := range cases {
		err := validateWorkspaceParent(st.GetWorkspace, tc.ws, tc.parent, tc.project)
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", tc.name, err)
		case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
			t.Errorf("%s: error %v, want %q", tc.name, err, tc.wantErr)
		}
	}
}

func TestWorkspaceStatusAndLineage(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "lineage", ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })

	dir := t.TempDir()
	lead, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Lead"})
	if err != nil {
		t.Fatal(err)
	}
	if lead.Workspace.CreatedBy != protocol.ProvenanceCLI || lead.Workspace.ParentWorkspaceID != "" {
		t.Fatalf("lead provenance: %+v", lead.Workspace)
	}
	worker, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: lead.Workspace.ProjectID, Title: "Worker", ParentWorkspaceID: lead.Workspace.ID})
	if err != nil {
		t.Fatal(err)
	}
	if worker.Workspace.ParentWorkspaceID != lead.Workspace.ID {
		t.Fatalf("worker parent: %q", worker.Workspace.ParentWorkspaceID)
	}
	if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), ParentWorkspaceID: lead.Workspace.ID}); err == nil || !strings.Contains(err.Error(), "another project") {
		t.Fatalf("cross-project parent: %v", err)
	}

	comment := "  Reproduced the auth failure; testing the credential-chain fix  "
	board := protocol.BoardInReview
	ws, err := cl.SetWorkspaceStatus(ctx, protocol.WorkspaceStatusRequest{WorkspaceID: worker.Workspace.ID, Comment: &comment, BoardStatus: &board})
	if err != nil {
		t.Fatal(err)
	}
	if ws.Comment != strings.TrimSpace(comment) || ws.CommentUpdatedAt == nil || ws.BoardStatus != protocol.BoardInReview {
		t.Fatalf("status: %+v", ws)
	}
	stamp := *ws.CommentUpdatedAt
	todo := protocol.BoardTodo
	if ws, err = cl.SetWorkspaceStatus(ctx, protocol.WorkspaceStatusRequest{WorkspaceID: worker.Workspace.ID, BoardStatus: &todo}); err != nil {
		t.Fatal(err)
	}
	if ws.Comment == "" || !ws.CommentUpdatedAt.Equal(stamp) || ws.BoardStatus != protocol.BoardTodo {
		t.Fatalf("board-only patch touched the comment: %+v", ws)
	}
	empty := ""
	if ws, err = cl.SetWorkspaceStatus(ctx, protocol.WorkspaceStatusRequest{WorkspaceID: worker.Workspace.ID, Comment: &empty}); err != nil {
		t.Fatal(err)
	}
	if ws.Comment != "" || ws.CommentUpdatedAt != nil {
		t.Fatalf("cleared comment: %+v", ws)
	}
	bad := protocol.WorkspaceBoardStatus("later")
	if _, err := cl.SetWorkspaceStatus(ctx, protocol.WorkspaceStatusRequest{WorkspaceID: worker.Workspace.ID, BoardStatus: &bad}); err == nil {
		t.Fatal("invalid board status accepted")
	}
	long := strings.Repeat("x", protocol.MaxWorkspaceCommentRunes+1)
	if _, err := cl.SetWorkspaceStatus(ctx, protocol.WorkspaceStatusRequest{WorkspaceID: worker.Workspace.ID, Comment: &long}); err == nil {
		t.Fatal("oversized comment accepted")
	}
	if _, err := cl.SetWorkspaceStatus(ctx, protocol.WorkspaceStatusRequest{WorkspaceID: worker.Workspace.ID}); err == nil {
		t.Fatal("empty patch accepted")
	}
}
