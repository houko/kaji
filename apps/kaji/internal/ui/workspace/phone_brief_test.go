//go:build !js

package workspace

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReadableReply(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"text", "All done.", "All done."},
		{"proposal", `{"action":"propose","reason":"No rehearsal yet.","brief":"Rehearse the launch","criteria":"One rehearsal"}`, "No rehearsal yet.\n\n**Rehearse the launch**\n\nOne rehearsal"},
		{"decision", `{"action":"hold","reason":"Nothing is missing."}`, "Nothing is missing."},
		{"other fields", `{"tasks":[]}`, "```json\n{\n  \"tasks\": []\n}\n```"},
		{"still arriving", `{"action":"propose","rea`, `{"action":"propose","rea`},
	} {
		if got := readableReply(c.in); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPhoneMessageCopyTextUsesRenderedAssistantReply(t *testing.T) {
	proposal := protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: `{"action":"propose","reason":"Needs a check.","brief":"Run it","criteria":"Green"}`}
	if got, want := phoneMessageCopyText(proposal), "Needs a check.\n\n**Run it**\n\nGreen"; got != want {
		t.Fatalf("assistant copy = %q, want %q", got, want)
	}
	prompt := protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "keep the exact prompt"}
	if got := phoneMessageCopyText(prompt); got != prompt.Text {
		t.Fatalf("user copy = %q, want %q", got, prompt.Text)
	}
}

func TestLongMessage(t *testing.T) {
	if longMessage("Fix the login page") || !longMessage(strings.Repeat("word ", 120)) || !longMessage(strings.Repeat("line\n", 20)) {
		t.Fatal("a message is cut by its length and its lines")
	}
	if !studioBrief("[Studio strategy]\nEvaluate") || studioBrief("Look at [Studio strategy]") {
		t.Fatal("only a prompt that starts with its kind is the daemon's")
	}
}
