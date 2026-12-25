package state

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newResendTest is a conversation of two answered prompts on screen, whose second one had a file.
func newResendTest(t *testing.T) (*AppState, *promptDaemon, *postQueue) {
	t.Helper()
	s, d, q := newPromptTestState(t)
	s.tsync, s.timelines = newTimelineSync(), map[string]*core.Signal[[]protocol.TimelineRow]{}
	row := func(seq int64, typ protocol.TimelineItemType, text string, atts ...protocol.SessionAttachment) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "se-1", Sequence: seq, Item: protocol.TimelineItem{Type: typ, Text: text, Attachments: atts}}
	}
	s.TimelineSignal("se-1").Set([]protocol.TimelineRow{
		row(1, protocol.TimelineUserMessage, "first"), row(2, protocol.TimelineAssistantMessage, "one"),
		row(3, protocol.TimelineUserMessage, "[Steer] second", protocol.SessionAttachment{Type: "image", Name: "error.png", Path: "error.png"}), row(4, protocol.TimelineAssistantMessage, "two"),
	})
	return s, d, q
}

// request waits for the next request of type typ, past those that reload the conversation.
func (d *promptDaemon) request(t *testing.T, typ string, out any) protocol.SessionMessage {
	t.Helper()
	for {
		var data json.RawMessage
		sm := d.next(t, &data)
		if sm.Type != typ {
			continue
		}
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
		return sm
	}
}

func sentRow(s *AppState, seq int64) protocol.TimelineRow {
	return s.TimelineSignal("se-1").GetUntracked()[seq-1]
}

func TestAnEditGoesOutInThePlaceOfTheMessage(t *testing.T) {
	s, d, q := newResendTest(t)
	s.ComposerDraft.Set("something else")
	s.Chat.EditMessage("se-1", sentRow(s, 3))
	if got := s.ComposerDraft.GetUntracked(); got != "second" || len(s.PendingAttachments.GetUntracked()) != 1 || !s.Chat.EditingMessage("se-1") {
		t.Fatalf("the composer changes %q with %d files", got, len(s.PendingAttachments.GetUntracked()))
	}
	s.SendPrompt("second, corrected")
	if got := s.ComposerDraft.GetUntracked(); got != "something else" || s.Chat.EditingMessage("se-1") || len(s.PendingAttachments.GetUntracked()) != 0 {
		t.Fatalf("after sending the composer holds %q", got)
	}
	var back protocol.RewindSessionRequest
	sm := d.request(t, protocol.MsgRewindSessionReq, &back)
	if back.SessionID != "se-1" || back.ToSequence != 3 || back.Mode != "conversation" || back.RewindFiles {
		t.Fatalf("went back with %+v", back)
	}
	d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
	var send protocol.SendSessionMessageRequest
	done := make(chan protocol.SessionMessage, 1)
	go func() { done <- d.request(t, protocol.MsgSendSessionMsgReq, &send) }()
	var sent protocol.SessionMessage
	q.drainUntil(t, "the message", func() bool {
		select {
		case sent = <-done:
			return true
		default:
			return false
		}
	})
	if send.Text != "second, corrected" || len(send.Attachments) != 1 {
		t.Fatalf("sent %+v", send)
	}

	// The conversation has gone back already, so a message that is refused must not be lost.
	d.answer(sent, protocol.SessionSnapshot{}, "the session is closed")
	q.drainUntil(t, "the message to come back", func() bool {
		return s.ComposerDraft.GetUntracked() == "second, corrected\n\nsomething else" && len(s.PendingAttachments.GetUntracked()) == 1
	})
}

func TestAnEditThatCannotGoBackStaysOpen(t *testing.T) {
	s, d, q := newResendTest(t)
	s.ComposerDraft.Set("something else")
	s.Chat.EditMessage("se-1", sentRow(s, 3))
	s.SendPrompt("second, corrected")
	d.answer(d.request(t, protocol.MsgRewindSessionReq, &protocol.RewindSessionRequest{}), protocol.SessionSnapshot{}, "a rewind is already in progress")
	q.drainUntil(t, "the edit to come back", func() bool { return s.Chat.EditingMessage("se-1") })
	if got := s.ComposerDraft.GetUntracked(); got != "second, corrected" {
		t.Fatalf("the composer holds %q", got)
	}
	s.Chat.CancelEdit("se-1")
	if got := s.ComposerDraft.GetUntracked(); got != "something else" || len(s.PendingAttachments.GetUntracked()) != 0 {
		t.Fatalf("leaving the edit leaves %q", got)
	}
}

func TestResendAsksBeforeItTakesMoreAway(t *testing.T) {
	again := func(s *AppState, seq int64) {
		r := sentRow(s, seq)
		s.ResendMessage(MessageResend{SessionID: "se-1", Seq: seq, Text: SentText(r), Attachments: r.Item.Attachments})
	}
	quiet := func(t *testing.T, d *promptDaemon) {
		t.Helper()
		select {
		case sm := <-d.requests:
			t.Fatalf("sent %s", sm.Type)
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Run("the last message goes at once", func(t *testing.T) {
		s, d, _ := newResendTest(t)
		again(s, 3)
		var back protocol.RewindSessionRequest
		d.request(t, protocol.MsgRewindSessionReq, &back)
		if back.ToSequence != 3 || s.Chat.PendingResend.GetUntracked() != nil {
			t.Fatalf("went back to %d", back.ToSequence)
		}
	})
	t.Run("an earlier message", func(t *testing.T) {
		s, d, _ := newResendTest(t)
		again(s, 1)
		quiet(t, d)
		if s.Chat.PendingResend.GetUntracked() == nil {
			t.Fatal("later messages go without a question")
		}
		s.ConfirmResend()
		var back protocol.RewindSessionRequest
		d.request(t, protocol.MsgRewindSessionReq, &back)
		if back.ToSequence != 1 {
			t.Fatalf("went back to %d", back.ToSequence)
		}
	})
	t.Run("a running turn", func(t *testing.T) {
		s, d, _ := newResendTest(t)
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusRunning}})
		s.Chat.EditMessage("se-1", sentRow(s, 3))
		s.SendPrompt("second, corrected")
		quiet(t, d)
		if s.Chat.PendingResend.GetUntracked() == nil || !s.Chat.EditingMessage("se-1") || s.ComposerDraft.GetUntracked() != "second" {
			t.Fatal("the edit waits for the answer in the composer")
		}
	})
	t.Run("waiting messages", func(t *testing.T) {
		s, d, _ := newResendTest(t)
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", QueuedMessages: []protocol.QueuedMessage{{ID: "q-1", Text: "next"}}}})
		again(s, 3)
		quiet(t, d)
		if s.Chat.PendingResend.GetUntracked() != nil {
			t.Fatal("asks about a message that could not take its place")
		}
	})
}

func TestAnEditOfAMessageThatIsGoneBecomesANewOne(t *testing.T) {
	s, d, _ := newResendTest(t)
	s.Chat.EditMessage("se-1", sentRow(s, 3))
	s.TimelineSignal("se-1").Set(s.TimelineSignal("se-1").GetUntracked()[:2])
	s.SendPrompt("second, corrected")
	if s.Chat.EditingMessage("se-1") || s.ComposerDraft.GetUntracked() != "second, corrected" || len(s.PendingAttachments.GetUntracked()) != 1 {
		t.Fatalf("the composer holds %q", s.ComposerDraft.GetUntracked())
	}
	s.SendPrompt("second, corrected")
	var send protocol.SendSessionMessageRequest
	d.request(t, protocol.MsgSendSessionMsgReq, &send)
	if send.Text != "second, corrected" {
		t.Fatalf("sent %q", send.Text)
	}
}

func TestAnEditOutlivesTheApp(t *testing.T) {
	backend := mapBackend{}
	s := newComposerTestState(backend)
	s.SelectedSessionID.Set("se-1")
	s.ComposerDraft.Set("something else")
	s.Chat.EditMessage("se-1", protocol.TimelineRow{SessionID: "se-1", Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "second"}})
	next := newComposerTestState(backend)
	next.SelectedSessionID.Set("se-1")
	if !core.Untracked(next.Scope, func() bool { return next.Chat.EditingMessage("se-1") }) {
		t.Fatal("the edit is gone")
	}
	next.Chat.CancelEdit("se-1")
	if got := next.ComposerDraft.GetUntracked(); got != "something else" {
		t.Fatalf("the draft came back as %q", got)
	}
}

func TestStashingAnEditEndsIt(t *testing.T) {
	s, _, _ := newResendTest(t)
	s.ComposerDraft.Set("something else")
	s.Chat.EditMessage("se-1", sentRow(s, 3))
	if !s.Chat.StashComposer() || s.Chat.EditingMessage("se-1") || s.ComposerDraft.GetUntracked() != "something else" {
		t.Fatalf("after the stash the composer holds %q", s.ComposerDraft.GetUntracked())
	}
}

func TestAnEditWaitsForAFileOnItsWay(t *testing.T) {
	s, d, _ := newResendTest(t)
	s.Chat.EditMessage("se-1", sentRow(s, 3))
	s.Chat.uploads.Set([]ComposerUpload{{ID: "up-1", Name: "photo.png", key: s.Chat.SessionDraftKey("se-1")}})
	if !s.sendEdit(s.Chat.SessionDraftKey("se-1"), "se-1", "second, corrected", nil) {
		t.Fatal("the composer does not change a message")
	}
	select {
	case sm := <-d.requests:
		t.Fatalf("sent %s without the file", sm.Type)
	case <-time.After(50 * time.Millisecond):
	}
	if !s.Chat.EditingMessage("se-1") {
		t.Fatal("the edit is gone")
	}
}
