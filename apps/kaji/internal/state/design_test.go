package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/packages/protocol"
)

func TestDesignKeepsChatAndWorkspaceDrafts(t *testing.T) {
	s, _ := newShareTestState(t, mapBackend{}, t.TempDir())
	s.SelectedAgentID.Set("ag-1")
	s.ComposerDraft.Set("private draft")
	s.PendingAttachments.Set([]protocol.AgentAttachment{{Name: "notes.pdf"}})
	d := s.DesignDraft()
	d.Text.Set("a calendar")
	s.SendDesignPrompt("create a calendar")
	out := core.Untracked(s.Scope, s.Outbox.Entries)
	if len(out) != 1 || out[0].AgentID != "ag-1" || out[0].Text != "create a calendar" || len(out[0].Attachments) != 0 {
		t.Fatalf("design outbox = %+v", out)
	}
	if s.ComposerDraft.GetUntracked() != "private draft" || len(s.PendingAttachments.GetUntracked()) != 1 {
		t.Fatal("chat draft changed")
	}
	d.ChangeSource("one.html")
	if d.Text.GetUntracked() != "" {
		t.Fatal("new design brief leaked to revision")
	}
	d.ChangeSource("")
	s.SelectedWorkspaceID.Set("ws-2")
	if s.DesignDraft().Text.GetUntracked() != "" {
		t.Fatal("design leaked across workspaces")
	}
	s.SelectedWorkspaceID.Set("ws-1")
	if s.DesignDraft().Text.GetUntracked() != "a calendar" {
		t.Fatal("design draft lost")
	}
}
