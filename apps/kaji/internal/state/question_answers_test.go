package state

import (
	"maps"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTypedAnswersGoUnderTheirQuestions(t *testing.T) {
	s, d, _ := newPromptTestState(t)
	s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer(nil), nil)
	s.QuestionDrafts = core.NewSignalFunc(s.Scope, questionDraftMap(nil), nil)
	q := protocol.SessionQuestionRequest{ID: "q1", SessionID: "se-1", Questions: []protocol.SessionQuestionItem{
		{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}},
		{Question: "What is it called?", MultiSelect: true},
	}}
	for _, text := range []string{"s", "sh", "shop"} {
		s.SetQuestionAnswer(q, 1, text)
	}
	s.SubmitQuestion(q)
	var req protocol.QuestionAnswerRequest
	d.next(t, &req)
	if want := map[string]string{"Database": "SQLite", "What is it called?": "shop"}; !maps.Equal(req.Answers, want) {
		t.Fatalf("answers = %v, want %v", req.Answers, want)
	}
}
