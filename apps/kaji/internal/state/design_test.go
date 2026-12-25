package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDesignKeepsChatAndWorkspaceDrafts(t *testing.T) {
	s, _ := newShareTestState(t, mapBackend{}, t.TempDir())
	s.SelectedSessionID.Set("se-1")
	s.ComposerDraft.Set("private draft")
	s.PendingAttachments.Set([]protocol.SessionAttachment{{Name: "notes.pdf"}})
	d := s.DesignDraft()
	d.Text.Set("a calendar")
	s.SendDesignPrompt("create a calendar")
	out := core.Untracked(s.Scope, s.Outbox.Entries)
	if len(out) != 1 || out[0].SessionID != "se-1" || out[0].Text != "create a calendar" || len(out[0].Attachments) != 0 {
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

func TestDesignSwitchRestoresEachBrief(t *testing.T) {
	s, _ := newShareTestState(t, mapBackend{}, t.TempDir())
	d := s.DesignDraft()
	d.Style.Set("Minimal")
	d.ChangeSource("guide.html")
	d.Text.Set("Increase contrast")
	d.Style.Set("Bento")
	d.Element.Set("h1 • Trail")
	d.Pending.Set("designs/web-next.html")
	d.ChangeSource("guide.html")
	if d.Pending.GetUntracked() != "designs/web-next.html" {
		t.Fatal("reselecting the file stopped tracking the revision")
	}
	d.ChangeSource("")
	if d.Text.GetUntracked() != "" || d.Style.GetUntracked() != "Minimal" || d.Element.GetUntracked() != "" {
		t.Fatal("new design settings changed")
	}
	d.ChangeSource("guide.html")
	if d.Text.GetUntracked() != "Increase contrast" || d.Style.GetUntracked() != "Bento" || d.Element.GetUntracked() != "h1 • Trail" {
		t.Fatal("revision lost its brief, style or selection")
	}
	if d.Pending.GetUntracked() != "designs/web-next.html" {
		t.Fatal("switching files lost pending revision")
	}
	d.ChangeSource("designs/web-next.html")
	d.ChangeSource("guide.html")
	if d.Pending.GetUntracked() != "" {
		t.Fatal("returning to the source reopened a completed generation")
	}
}
