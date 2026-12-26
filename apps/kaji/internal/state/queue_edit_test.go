package state

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (q *postQueue) empty() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.fns) == 0
}

func TestEditedQueuedMessageJoinsTheDraft(t *testing.T) {
	spec := protocol.SessionAttachment{Name: "spec.md", Path: "docs/spec.md"}
	shot := protocol.SessionAttachment{Type: "image", Name: "error.png", Path: "error.png"}
	msg := protocol.QueuedMessage{ID: "m", Text: "Run the tests", Attachments: []protocol.SessionAttachment{spec}}

	// edit edits msg of session, runs meanwhile while the daemon has not answered, and applies its answer.
	edit := func(t *testing.T, s *AppState, d *promptDaemon, q *postQueue, session, refusal string, meanwhile func()) {
		t.Helper()
		s.EditQueuedMessage(session, msg)
		var req protocol.QueueRemoveRequest
		sm := d.next(t, &req)
		if sm.Type != protocol.MsgSessionQueueRemoveReq || req.SessionID != session || req.MessageID != "m" {
			t.Fatalf("sent %s %+v", sm.Type, req)
		}
		if meanwhile != nil {
			meanwhile()
		}
		q.drain()
		d.answer(sm, protocol.SessionSnapshot{ID: session}, refusal)
		if refusal != "" {
			// What follows a refusal is only a notice, so wait for the answer to arrive.
			for deadline := time.Now().Add(5 * time.Second); q.empty(); time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("waited in vain for the refusal")
				}
			}
			q.drain()
			return
		}
		q.drainUntil(t, "the message to come back", func() bool {
			return s.Chat.QueueJoined.GetUntracked() != "" || len(s.Chat.Recovered(s.Chat.SessionDraftKey(session))) > 0
		})
	}
	check := func(t *testing.T, s *AppState, text string, atts ...protocol.SessionAttachment) {
		t.Helper()
		if got := s.ComposerDraft.GetUntracked(); got != text {
			t.Errorf("the composer holds %q, want %q", got, text)
		}
		if got := s.PendingAttachments.GetUntracked(); !slices.Equal(got, atts) {
			t.Errorf("the composer has the attachments %+v, want %+v", got, atts)
		}
	}
	joined := func(t *testing.T, s *AppState, pane string) {
		t.Helper()
		if got := s.Chat.QueueJoined.GetUntracked(); got != pane {
			t.Errorf("the composer of %q takes the focus, want %q", got, pane)
		}
		if n := len(s.Chat.Recovered(s.Chat.SessionDraftKey("se-1"))); n != 0 {
			t.Errorf("%d messages were put aside as well", n)
		}
	}

	t.Run("empty composer", func(t *testing.T) {
		s, d, q := newPromptTestState(t)
		edit(t, s, d, q, "se-1", "", nil)
		check(t, s, "Run the tests", spec)
		joined(t, s, ChatPaneMain)
	})

	t.Run("over a draft", func(t *testing.T) {
		s, d, q := newPromptTestState(t)
		s.ComposerDraft.Set("Then commit")
		s.PendingAttachments.Set([]protocol.SessionAttachment{shot, spec})
		edit(t, s, d, q, "se-1", "", nil)
		check(t, s, "Run the tests\n\nThen commit", spec, shot)
		joined(t, s, ChatPaneMain)
	})

	t.Run("typing meanwhile", func(t *testing.T) {
		s, d, q := newPromptTestState(t)
		s.ComposerDraft.Set("Then")
		edit(t, s, d, q, "se-1", "", func() { s.ComposerDraft.Set("Then commit") })
		check(t, s, "Run the tests\n\nThen commit", spec)
		joined(t, s, ChatPaneMain)
	})

	t.Run("dictating", func(t *testing.T) {
		s, d, q := newPromptTestState(t)
		s.VoiceRecording.Set(true)
		draft := s.newDictationDraft()
		draft.write("then commit")
		edit(t, s, d, q, "se-1", "", nil)
		check(t, s, "Run the tests\n\nthen commit", spec)
		if s.VoiceRecording.GetUntracked() || draft.live() {
			t.Error("the recording goes on")
		}
	})

	t.Run("another conversation on screen", func(t *testing.T) {
		s, d, q := newPromptTestState(t)
		s.ComposerDraft.Set("Then commit")
		edit(t, s, d, q, "se-1", "", func() {
			s.SelectedSessionID.Set("se-2")
			s.ComposerDraft.Set("Look at the docs")
		})
		check(t, s, "Look at the docs")
		if saved := s.Chat.Recovered(s.Chat.SessionDraftKey("se-1")); len(saved) != 1 || saved[0].Text != "Run the tests" || s.Chat.QueueJoined.GetUntracked() != "" {
			t.Errorf("put aside: %+v", saved)
		}
		s.SelectedSessionID.Set("se-1")
		check(t, s, "Then commit")
	})

	t.Run("refused", func(t *testing.T) {
		s, d, q := newPromptTestState(t)
		s.ComposerDraft.Set("Then commit")
		edit(t, s, d, q, "se-1", "queued message m not found", nil)
		check(t, s, "Then commit")
		joined(t, s, "")
	})

	t.Run("split", func(t *testing.T) {
		s, d, q := newPromptTestState(t)
		s.ComposerDraft.Set("Look at the docs")
		s.SplitSessionID.Set("se-2")
		s.SplitPane.Set(PaneSessionChat)
		s.SplitDraft.Set("Then commit")
		edit(t, s, d, q, "se-2", "", nil)
		if got := s.SplitDraft.GetUntracked(); got != "Run the tests\n\nThen commit" {
			t.Errorf("the split composer holds %q", got)
		}
		check(t, s, "Look at the docs")
		joined(t, s, ChatPaneSplit)
	})
}
