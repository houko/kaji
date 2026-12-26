package state

import (
	"maps"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNotificationAnswer(t *testing.T) {
	question := func(optionsOnly bool) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: "s1", PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q1", Questions: []protocol.SessionQuestionItem{{
			Header: "Storage", Question: "Which one?", OptionsOnly: optionsOnly, Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}},
		}}}}}
	}
	for _, tt := range []struct {
		name    string
		session protocol.SessionSnapshot
		action  notificationReply
		text    string
		want    map[string]string
	}{
		{"an option", question(false), notificationReply{Question: "q1", Option: "PostgreSQL"}, "", map[string]string{"Storage": "PostgreSQL"}},
		{"typed text", question(false), notificationReply{Question: "q1"}, "DuckDB", map[string]string{protocol.QuestionNotes: "DuckDB"}},
		{"nothing typed", question(false), notificationReply{Question: "q1"}, "", nil},
		{"typed text where only the options count", question(true), notificationReply{Question: "q1"}, "DuckDB", nil},
		{"an option that is gone", question(false), notificationReply{Question: "q1", Option: "MySQL"}, "", nil},
		{"another question", question(false), notificationReply{Question: "q0", Option: "SQLite"}, "", nil},
		{"answered meanwhile", protocol.SessionSnapshot{ID: "s1"}, notificationReply{Question: "q1", Option: "SQLite"}, "", nil},
	} {
		req, ok := notificationAnswer(tt.session, tt.action, tt.text)
		if ok != (tt.want != nil) || !maps.Equal(req.Answers, tt.want) {
			t.Errorf("%s: answers %v (%v), want %v", tt.name, req.Answers, ok, tt.want)
		}
		if ok && (req.SessionID != "s1" || req.QuestionID != "q1" || !req.Approved) {
			t.Errorf("%s: request %+v", tt.name, req)
		}
	}
}

func TestReplyIsTakenByOneWindow(t *testing.T) {
	replyWindows.Store("test-main", true)
	replyWindows.Store("test-second", true)
	t.Cleanup(func() {
		replyWindows.Delete("test-main")
		replyWindows.Delete("test-second")
	})
	main, second := &AppState{replyWindow: "test-main"}, &AppState{replyWindow: "test-second"}
	for window, want := range map[string][2]bool{"test-main": {true, false}, "test-second": {false, true}, "of an earlier run": {true, false}} {
		if got := [2]bool{main.takesReply(window, true), second.takesReply(window, false)}; got != want {
			t.Errorf("a reply of window %q is taken by %v, want %v", window, got, want)
		}
	}
}
