//go:build !js

package sessioncmd

import (
	"maps"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestQuestionAnswers(t *testing.T) {
	options := []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "Postgres, managed"}, {Label: "None"}}
	one := protocol.SessionQuestionItem{Header: "Storage", Question: "Which store?", Options: options}
	many := protocol.SessionQuestionItem{Question: "Which stores?", Options: options, MultiSelect: true}
	open := protocol.SessionQuestionItem{Question: "How many?"}
	form := func(items ...protocol.SessionQuestionItem) protocol.SessionQuestionRequest {
		return protocol.SessionQuestionRequest{Kind: "question", Questions: items}
	}
	for _, c := range []struct {
		name  string
		q     protocol.SessionQuestionRequest
		args  []string
		want  map[string]string
		fails string
	}{
		{name: "number", q: form(one), args: []string{"2"}, want: map[string]string{"Storage": "Postgres, managed"}},
		{name: "label", q: form(one), args: []string{"sqlite"}, want: map[string]string{"Storage": "SQLite"}},
		{name: "own words", q: form(one), args: []string{"use", "redis"}, want: map[string]string{"Storage": "use redis"}},
		{name: "several", q: form(many), args: []string{"3, 1,sqlite"}, want: map[string]string{"Which stores?": "None, SQLite"}},
		{name: "label with a comma", q: form(many), args: []string{"postgres, managed"}, want: map[string]string{"Which stores?": "Postgres, managed"}},
		{name: "number without options", q: form(open), args: []string{"9"}, want: map[string]string{"How many?": "9"}},
		{name: "two questions", q: form(one, open), args: []string{"1", "2"}, want: map[string]string{"Storage": "SQLite", "How many?": "2"}},
		{name: "missing answer", q: form(one, open), args: []string{"1"}, fails: "asked 2 questions"},
		{name: "no such option", q: form(one), args: []string{"4"}, fails: "options 1–3"},
		{name: "no such option of several", q: form(many), args: []string{"1,0"}, fails: "options 1–3"},
		{name: "empty", q: form(one), args: []string{" "}, fails: "empty answer"},
		{name: "plan", q: protocol.SessionQuestionRequest{Kind: "plan"}, args: []string{"yes"}, fails: "question approve or kaji question decline"},
	} {
		got, err := questionAnswers(c.q, c.args)
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) {
				t.Errorf("%s: %v", c.name, err)
			}
		} else if err != nil || !maps.Equal(got, c.want) {
			t.Errorf("%s: %v %v", c.name, got, err)
		}
	}
}

func TestSelectQuestion(t *testing.T) {
	a := protocol.SessionSnapshot{ID: "se-1"}
	if _, err := selectQuestion(a, ""); err == nil {
		t.Fatal("selected a question of a session without any")
	}
	a.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q1"}, {ID: "q2"}}
	if _, err := selectQuestion(a, ""); err == nil || !strings.Contains(err.Error(), "--question") {
		t.Fatalf("ambiguous selection: %v", err)
	}
	if q, err := selectQuestion(a, "q2"); err != nil || q.ID != "q2" {
		t.Fatalf("selected %q, %v", q.ID, err)
	}
	if _, err := selectQuestion(a, "q3"); err == nil {
		t.Fatal("selected an unknown question")
	}
}
