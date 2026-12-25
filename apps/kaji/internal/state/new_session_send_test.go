package state

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func hasSession(s *AppState, id string) bool {
	return slices.ContainsFunc(s.Sessions.GetUntracked(), func(a protocol.SessionSnapshot) bool { return a.ID == id })
}

// TestAStartedSessionLeavesTheConversationOpenedMeanwhile answers a creation and a fork late, when the user may be elsewhere.
func TestAStartedSessionLeavesTheConversationOpenedMeanwhile(t *testing.T) {
	started := protocol.SessionSnapshot{ID: "se-new", WorkspaceID: "ws-1", Title: "New"}
	for name, start := range map[string]struct {
		from string
		run  func(*AppState)
		kind string
	}{
		"new session": {"", func(s *AppState) { s.SendPrompt("start here") }, protocol.MsgCreateSessionReq},
		"fork":        {"se-1", func(s *AppState) { s.ForkSession("se-1", 3) }, protocol.MsgForkSessionReq},
	} {
		for place, c := range map[string]struct {
			move    func(*AppState)
			session string
			added   bool
		}{
			"still there":       {func(*AppState) {}, "se-new", true},
			"another session":   {func(s *AppState) { s.SelectedSessionID.Set("se-2") }, "se-2", true},
			"another workspace": {func(s *AppState) { s.SelectedWorkspaceID.Set("ws-2"); s.SelectedSessionID.Set("") }, "", true},
			"another host":      {func(s *AppState) { s.ActiveHostID.Set("studio") }, start.from, false},
		} {
			t.Run(name+"/"+place, func(t *testing.T) {
				s, d, q := newPromptTestState(t)
				s.tsync = newTimelineSync()
				s.SelectedSessionID.Set(start.from)
				toasts := countToasts(s)
				start.run(s)
				var req map[string]any
				sm := d.next(t, &req)
				if sm.Type != start.kind {
					t.Fatalf("sent %s", sm.Type)
				}
				c.move(s)
				// The reply is handled only once the queue is drained, so what follows it is what the user did first.
				d.answer(sm, started, "")
				if !c.added {
					for range 20 {
						time.Sleep(5 * time.Millisecond)
						q.drain()
					}
				} else {
					q.drainUntil(t, "the session", func() bool { return hasSession(s, "se-new") })
				}
				if got := s.SelectedSessionID.GetUntracked(); got != c.session {
					t.Errorf("%q is on screen, want %q", got, c.session)
				}
				if hasSession(s, "se-new") != c.added {
					t.Errorf("the new session is listed: %v", !c.added)
				}
				if c.added && c.session != "se-new" && toasts() != 1 {
					t.Error("nothing leads to the session that started")
				}
			})
		}
	}
}

func TestSendToANewSessionLeavesTheOneOnScreenAlone(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.tsync = newTimelineSync()
	// The composer still holds what another conversation was set up with, as after opening this one from a board.
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", Provider: "codex", Mode: "auto", ProviderOptions: map[string]any{"fast": true}}})
	s.ComposerProvider.Set("claude")
	s.ComposerModel.Set("big")
	s.ComposerMode.Set("plan")
	s.ComposerThinking.Set("high")
	s.ComposerDraft.Set("/goal fix the login")
	s.SendPromptToNewSession("/goal fix the login")
	var req protocol.CreateSessionRequest
	sm := d.next(t, &req)
	if sm.Type != protocol.MsgCreateSessionReq || req.WorkspaceID != "ws-1" || req.Prompt != "/goal fix the login" || req.Config.Provider != "codex" || req.Config.Model != "" || req.Config.Mode != "auto" || req.Config.ThinkingOption != "" || req.Config.ProviderOptions["fast"] != true {
		t.Fatalf("sent %s %+v", sm.Type, req)
	}
	d.sentNothing(t)
	if got := s.SelectedSessionID.GetUntracked(); got != "" {
		t.Fatalf("%q stays on screen", got)
	}
	if provider, model := s.ComposerProvider.GetUntracked(), s.ComposerModel.GetUntracked(); provider != "codex" || model != "" {
		t.Fatalf("the draft is set up for %q with model %q", provider, model)
	}

	// Refused, the message is back where the new session would have started.
	d.answer(sm, protocol.SessionSnapshot{}, "no such model")
	q.drainUntil(t, "the draft", func() bool { return s.ComposerDraft.GetUntracked() == "/goal fix the login" })
	if got := s.Chat.Draft(s.Chat.SessionDraftKey("se-1")); !got.empty() {
		t.Fatalf("the session that was on screen has %+v", got)
	}
}
