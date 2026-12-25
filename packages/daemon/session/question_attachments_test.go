package session

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFoldQuestionAttachments(t *testing.T) {
	cwd := filepath.Join(string(filepath.Separator), "work", "repo")
	req := protocol.QuestionAnswerRequest{
		Answers: map[string]string{"Storage": "SQLite WAL"},
		Attachments: map[string][]protocol.SessionAttachment{
			"Storage": {{Name: "a.png", Path: ".kaji/uploads/a.png"}, {Name: "b.sql", Path: filepath.Join(cwd, "b.sql")}},
			"Notes":   {{Name: "c.txt", Path: ".kaji/uploads/c.txt"}},
		},
	}
	got, err := foldQuestionAttachments(req, cwd)
	if err != nil {
		t.Fatal(err)
	}
	want := "SQLite WAL\n\nAttached files:\n- " + filepath.Join(cwd, ".kaji", "uploads", "a.png") + "\n- " + filepath.Join(cwd, "b.sql")
	if got.Answers["Storage"] != want {
		t.Fatalf("answer with attachments = %q, want %q", got.Answers["Storage"], want)
	}
	if got.Answers["Notes"] != "Attached files:\n- "+filepath.Join(cwd, ".kaji", "uploads", "c.txt") {
		t.Fatalf("attachments alone answer the question: %q", got.Answers["Notes"])
	}
	if got.Attachments != nil || req.Answers["Storage"] != "SQLite WAL" {
		t.Fatal("folding must not keep attachments or change the caller's answers")
	}

	for _, p := range []string{"../escape.txt", filepath.Join(string(filepath.Separator), "etc", "passwd"), ""} {
		bad := protocol.QuestionAnswerRequest{Attachments: map[string][]protocol.SessionAttachment{"Q": {{Path: p}}}}
		if _, err := foldQuestionAttachments(bad, cwd); err == nil {
			t.Errorf("path %q outside the session's directory was accepted", p)
		}
	}
	tooMany := protocol.QuestionAnswerRequest{Attachments: map[string][]protocol.SessionAttachment{"Q": make([]protocol.SessionAttachment, protocol.MaxQuestionAttachments+1)}}
	if _, err := foldQuestionAttachments(tooMany, cwd); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("too many attachments: %v", err)
	}
}
