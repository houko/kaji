package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSideChatTestState is the composer test state with a session, its side chat and the timelines they show.
func newSideChatTestState(t *testing.T) *AppState {
	t.Helper()
	s := newComposerTestState(mapBackend{})
	s.timelines = map[string]*core.Signal[[]protocol.TimelineRow]{}
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "se-main", WorkspaceID: "ws-1", Title: "Refactor the lexer"},
		{ID: "se-side", WorkspaceID: "ws-1", Title: "Which test is flaky?", ParentSessionID: "se-main", SideChatOf: "se-main"},
	})
	return s
}

func TestSideChatSlashCommands(t *testing.T) {
	s := newSideChatTestState(t)

	// Without a session on screen the command stays in the composer.
	if !s.handleSlashCommand("/btw is it done?") {
		t.Fatal("/btw was not handled")
	}
	if got := s.ComposerDraft.GetUntracked(); got != "/btw is it done?" {
		t.Fatalf("draft = %q, want the command kept", got)
	}

	// /side and /btw start beside the selected session; a start that fails puts the question back as a /side command with its attachments. This state has no daemon client, so every start fails.
	s.SelectedSessionID.Set("se-main")
	s.ComposerDraft.Set("")
	file := protocol.SessionAttachment{Type: "file", Name: "lexer.go", Path: "lexer.go"}
	s.PendingAttachments.Set([]protocol.SessionAttachment{file})
	for _, cmd := range []string{"/btw   which test is flaky?", "/SIDE which test is flaky?"} {
		if !s.handleSlashCommand(cmd) {
			t.Fatalf("%q was not handled", cmd)
		}
		got := s.Chat.Draft(s.Chat.SessionDraftKey("se-main"))
		if got.Text != "/side which test is flaky?" || len(got.Attachments) != 1 || got.Attachments[0].Path != "lexer.go" {
			t.Fatalf("%q restored %+v", cmd, got)
		}
		s.ComposerDraft.Set("")
	}

	// From a side chat opened in the main view, a new side chat goes beside its parent.
	s.SelectedSessionID.Set("se-side")
	if got := s.sideChatParent(); got != "se-main" {
		t.Fatalf("side chat parent = %q, want se-main", got)
	}
}

func TestSideChatsOfListsOnlyLiveSideChats(t *testing.T) {
	s := newSideChatTestState(t)
	s.Sessions.Update(func(list []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		return append(append([]protocol.SessionSnapshot(nil), list...),
			protocol.SessionSnapshot{ID: "se-child", ParentSessionID: "se-main"},
			protocol.SessionSnapshot{ID: "se-old", SideChatOf: "se-main", Archived: true},
		)
	})
	got := core.Untracked(s.Scope, func() []protocol.SessionSnapshot { return s.SideChatsOf("se-main") })
	if len(got) != 1 || got[0].ID != "se-side" {
		t.Fatalf("SideChatsOf = %+v, want only se-side", got)
	}
}

func TestAddSideChatToChatQuotesLatestAnswer(t *testing.T) {
	s := newSideChatTestState(t)
	s.SelectedSessionID.Set("se-main")
	s.TimelineSignal("se-side").Set([]protocol.TimelineRow{
		{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Which test is flaky?"}},
		{Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "TestRetry races the timer."}},
		{Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Still writ", Streaming: true}},
	})

	s.AddSideChatToChat("se-side")
	s.AddSideChatToChat("se-side")
	atts := s.Chat.Draft(s.Chat.SessionDraftKey("se-main")).Attachments
	if len(atts) != 1 {
		t.Fatalf("attachments = %+v, want one side chat answer", atts)
	}
	a := atts[0]
	if a.Type != protocol.AttachmentSideChatResult || a.Path != "se-side" || a.Name != "Which test is flaky?" || a.Data != "TestRetry races the timer." {
		t.Fatalf("unexpected side chat answer chip: %+v", a)
	}
	if got := ContextAttachmentLabel(a); got != "“TestRetry races the timer.”" {
		t.Fatalf("chip label = %q", got)
	}
}

func TestSideChatUnusedUntilItGetsAMessage(t *testing.T) {
	s := newSideChatTestState(t)
	side := protocol.SessionSnapshot{ID: "se-side", SideChatOf: "se-main"}
	if !s.sideChatUnused(side) {
		t.Fatal("a side chat with no messages is unused")
	}
	if s.sideChatUnused(protocol.SessionSnapshot{ID: "se-side", SideChatOf: "se-main", Status: protocol.SessionStatusRunning}) {
		t.Fatal("a running side chat is in use")
	}
	s.TimelineSignal("se-side").Set([]protocol.TimelineRow{{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "hi"}}})
	if s.sideChatUnused(side) {
		t.Fatal("a side chat with a user message is in use")
	}
}

func TestCompactWithoutSessionStaysInComposer(t *testing.T) {
	s := newSideChatTestState(t)
	if !s.handleSlashCommand("/compact keep the API notes") {
		t.Fatal("/compact without a session was sent to the daemon as plain text")
	}
	if got := s.ComposerDraft.GetUntracked(); got != "/compact keep the API notes" {
		t.Fatalf("draft = %q, want the command kept", got)
	}
}
