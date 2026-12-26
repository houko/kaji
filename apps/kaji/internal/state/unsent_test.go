package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What a bot, a group, a work item or a session did not get goes back into the field it was written in, and into no other.
func TestMessageThatWasNotTakenComesBack(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	d.fail("the disk is full", protocol.MsgBotChatReq, protocol.MsgBotGroupSendReq, protocol.MsgBotItemReplyReq, protocol.MsgSendSessionMsgReq)
	b.Items.Set([]protocol.BotItem{{ID: "one", SuggestedReplies: []string{"Go on"}}})
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "one", WorkspaceID: "a", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished}})
	app.Settle()
	row, ok := s.Home.selectedUntracked()
	if !ok || row.Session.ID != "one" {
		t.Fatalf("Home shows %+v", row)
	}

	for name, c := range map[string]struct {
		field func(id string) string
		send  func(text string)
	}{
		"bot":   {UnsentToBot, func(text string) { b.ChatWithOptions("one", text, true) }},
		"group": {UnsentToGroup, func(text string) { b.SendGroupMessage("one", text, "question") }},
		"item":  {UnsentToItem, func(text string) { b.ReplyItem("one", text) }},
		"home":  {UnsentFromHome, func(text string) { s.Home.Reply(text) }},
	} {
		// Not a subtest: it would run on another goroutine than the one the app's state belongs to.
		shown, text := core.NewSignal(s.Scope, "one"), core.NewSignal(s.Scope, "")
		var back Unsent
		s.ReturnUnsent(s.Scope, func() string { return c.field(shown.Get()) }, text, func(u Unsent) { back = u })
		comesBack := func(want string) {
			t.Helper()
			app.WaitUntil(5*time.Second, func() bool { return text.GetUntracked() == want })
		}
		waits := func() {
			t.Helper()
			app.WaitUntil(5*time.Second, func() bool { return len(s.unsent.GetUntracked()) == 1 })
		}

		c.send("Ship it")
		comesBack("Ship it")
		if want := (Unsent{Text: "Ship it", NewChat: name == "bot"}); name != "group" && back != want {
			t.Errorf("%s: came back as %+v", name, back)
		}
		if name == "group" && back.ReplyToID != "question" {
			t.Errorf("%s: came back as an answer to %q", name, back.ReplyToID)
		}

		// What is written meanwhile stays, and the message comes once the field is free.
		text.Set("Something else")
		c.send("Ship it now")
		waits()
		if got := text.GetUntracked(); got != "Something else" {
			t.Errorf("%s: the field holds %q", name, got)
		}
		text.Set("")
		comesBack("Ship it now")

		text.Set("")
		c.send("Ship it later")
		shown.Set("two")
		waits()
		if got := text.GetUntracked(); got != "" {
			t.Errorf("%s: the next one's field holds %q", name, got)
		}
		shown.Set("one")
		comesBack("Ship it later")
	}

	b.ReplyItem("one", "Go on")
	settleAnswers(app)
	if left := s.unsent.GetUntracked(); len(left) != 0 {
		t.Errorf("a suggested reply came back: %+v", left)
	}
}

// Without a connection nothing is sent either.
func TestMessageWrittenWithoutAConnectionComesBack(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	s.mu.Lock()
	cl := s.client
	s.client = nil
	s.mu.Unlock()
	t.Cleanup(func() { _ = cl.Close() })
	s.Bots.ChatWithOptions("bot", "to the bot", false)
	s.Bots.SendGroupMessage("group", "to the group", "")
	s.Bots.ReplyItem("item", "about the item")
	app.Settle()
	for to, want := range map[string]string{UnsentToBot("bot"): "to the bot", UnsentToGroup("group"): "to the group", UnsentToItem("item"): "about the item"} {
		if got := s.unsent.GetUntracked()[to].Text; got != want {
			t.Errorf("%s keeps %q, want %q", to, got, want)
		}
	}
}

// Home's reply to a permission of another computer is the reason it is denied for.
func TestReasonThatDidNotReachAnotherComputerComesBack(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	created := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	ag := protocol.SessionSnapshot{ID: "far", WorkspaceID: "w", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p", SessionID: "far", CreatedAt: created}}}
	s.RemoteSessions.Set(map[string]RemoteHost{"studio": {ID: "studio", ServerID: "studio", Hub: true, Status: RemoteOnline, Workspaces: []protocol.Workspace{{ID: "w"}}, Sessions: []protocol.SessionSnapshot{ag}}})
	text := core.NewSignal(s.Scope, "")
	s.ReturnUnsent(s.Scope, func() string { return UnsentFromHome("far") }, text, nil)
	card := SlotCard{Kind: SlotPermission, HostID: "studio", ServerID: "studio", Session: ag, Permission: ag.PendingPermissions[0]}
	if !s.DecidePermission(card, protocol.PermissionDeny, "Not on main") {
		t.Fatal("the denial was not sent")
	}
	app.WaitUntil(5*time.Second, func() bool { return text.GetUntracked() == "Not on main" })
}

// What was picked, noted and attached for a question of another computer is there again when the answer did not arrive, unless something else was entered since.
func TestAnswerThatWasNotTakenKeepsItsDraft(t *testing.T) {
	question := protocol.SessionQuestionRequest{ID: "q", SessionID: "far", Questions: []protocol.SessionQuestionItem{{Header: "Look", Options: []protocol.SessionQuestionOption{{Label: "Light"}, {Label: "Dark"}}}}}
	ag := protocol.SessionSnapshot{ID: "far", PendingQuestions: []protocol.SessionQuestionRequest{question}}
	card := SlotCard{Kind: SlotQuestion, HostID: "studio", Session: ag, Question: question}
	for name, c := range map[string]struct {
		q    protocol.SessionQuestionRequest
		send func(s *AppState)
	}{
		"a card":     {card.DraftQuestion(), func(s *AppState) { s.ApproveCard(card, false) }},
		"a question": {question, func(s *AppState) { s.SubmitQuestion(question) }},
	} {
		t.Run(name, func(t *testing.T) {
			s, d, q := newPromptTestState(t)
			s.remoteSessions.inFlight, s.remoteSessions.tried = map[string]bool{}, map[string]time.Time{}
			s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer(nil), nil)
			s.QuestionDrafts = core.NewSignalFunc(s.Scope, questionDraftMap(nil), nil)
			studio := map[string]RemoteHost{"studio": {ID: "studio", Hub: true, Status: RemoteOnline, Sessions: []protocol.SessionSnapshot{ag}}}
			// fail sends the answer, has it refused after meanwhile, and lists the host with the question again.
			fail := func(meanwhile func()) {
				t.Helper()
				s.RemoteSessions.Set(studio)
				c.send(s)
				var req struct {
					Data protocol.QuestionAnswerRequest `json:"data"`
				}
				sent := d.next(t, &req)
				if req.Data.Answers["Look"] != "Dark" {
					t.Fatalf("sent %+v", req.Data)
				}
				meanwhile()
				d.answer(sent, protocol.SessionSnapshot{}, "no answer")
				q.drainUntil(t, "the refusal", func() bool { return len(d.requests) > 0 })
				var list protocol.HostRouteCallRequest
				d.answerWith(d.next(t, &list), []protocol.Workspace{})
				d.answerWith(d.next(t, &list), []protocol.SessionSnapshot{ag})
				q.drainUntil(t, "the list", func() bool { return !s.remoteSessions.inFlight["studio"] })
			}
			s.PickQuestionOption(c.q, 0, "Dark")
			s.SetQuestionNotes(c.q, "Like the terminal")
			files := []protocol.SessionAttachment{{Name: "look.png", Path: "look.png"}}
			s.QuestionDrafts.Set(questionDraftMap{c.q.ID: {"Look": files}})

			fail(func() {
				if got := s.QuestionAnswers.GetUntracked(); len(got) != 0 {
					t.Errorf("the answer on its way is still a draft: %+v", got)
				}
			})
			if got := core.Untracked(s.Scope, func() QuestionAnswer { return s.QuestionAnswerOf(c.q) }); got.Picked["Look"] != "Dark" || got.Notes != "Like the terminal" {
				t.Errorf("the answer is %+v", got)
			}
			if got := s.QuestionDrafts.GetUntracked()[c.q.ID]["Look"]; !slices.Equal(got, files) {
				t.Errorf("the files are %+v", got)
			}

			fail(func() { s.SetQuestionNotes(c.q, "Never mind") })
			if got := core.Untracked(s.Scope, func() QuestionAnswer { return s.QuestionAnswerOf(c.q) }); got.Notes != "Never mind" {
				t.Errorf("what was entered since became %+v", got)
			}
		})
	}
}
