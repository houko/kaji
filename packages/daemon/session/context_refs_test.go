//go:build !js

package session

import (
	"strconv"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestResolveContextAttachments(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	self, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Recipient"}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Login fix"}})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", protocol.ResponseQuoteMaxChars+50)
	got := mgr.resolveContextAttachments(self.ID, []protocol.SessionAttachment{
		{Type: protocol.AttachmentSessionRef, Path: other.ID, Name: "stale title", Data: "smuggled"},
		{Type: protocol.AttachmentSessionRef, Path: self.ID, Name: "itself"},
		{Type: protocol.AttachmentSessionRef, Path: "se-missing", Name: "gone"},
		{Type: protocol.AttachmentResponseQuote, Path: "msg-1", Data: long},
		{Type: protocol.AttachmentResponseQuote, Path: "msg-2", Data: "  \n "},
		{Type: protocol.AttachmentFileQuote, Path: "a.md", Name: "a.md:1", Data: " \n"},
		{Type: protocol.AttachmentTerminalQuote, Name: "zsh", Data: " \n"},
		{Type: "uploaded_file", Name: "notes.txt", Path: ".kaji/uploads/notes.txt"},
	})
	if len(got) != 3 {
		t.Fatalf("got %d attachments, want the reference, the clipped quote and the file: %+v", len(got), got)
	}
	if got[0].Name != "Login fix" || got[0].Data != "" {
		t.Errorf("session reference = %+v, want the current title and no data", got[0])
	}
	if n := len([]rune(got[1].Data)); n != protocol.ResponseQuoteMaxChars {
		t.Errorf("quote is %d chars, want %d", n, protocol.ResponseQuoteMaxChars)
	}
	if got[2].Type != "uploaded_file" {
		t.Errorf("file attachment changed: %+v", got[2])
	}
}

func TestActivityPagesBackWithOffset(t *testing.T) {
	mgr, _, st := newOrchestrationManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	// More entries than one page of rows, so paging has to read back across pages.
	for i := 0; i < 450; i++ {
		if _, err := st.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "r" + strconv.Itoa(i), Text: "reply " + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	newest, err := mgr.Activity(ag.ID, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if newest.Content != "reply 448\n\nreply 449" || !newest.HasMore {
		t.Fatalf("newest page = %+v", newest)
	}
	deep, err := mgr.Activity(ag.ID, 3, 400)
	if err != nil {
		t.Fatal(err)
	}
	if deep.Content != "reply 47\n\nreply 48\n\nreply 49" || !deep.HasMore {
		t.Fatalf("page at offset 400 = %+v", deep)
	}
	oldest, err := mgr.Activity(ag.ID, 10, 445)
	if err != nil {
		t.Fatal(err)
	}
	if oldest.UpdateCount != 5 || !strings.HasPrefix(oldest.Content, "reply 0\n") || oldest.HasMore {
		t.Fatalf("oldest page = %+v", oldest)
	}
}
