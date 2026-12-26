package chatview

import (
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Event is something the daemon told the session about: another session finishing or asking, a lock changing hands, or checks failing.
type Event struct {
	// Name is the row's tool name, as session_finished.
	Name string
	// Source names who or what it is about: a session's title, a lock, a plugin or a change request.
	Source string
	// Text is the message the session received, and Preview its first line that says more than Name and Source do, for the events that need a look: a failure, a question and a message.
	Text, Preview string
}

// EventOf reads the event row shows. It is false for a tool call of the session's own.
func EventOf(row protocol.TimelineRow) (Event, bool) {
	d := row.Item.Detail
	if row.Item.Type != protocol.TimelineToolCall || d == nil || !strings.HasPrefix(row.Item.CallID, "kaji-session-message:") {
		return Event{}, false
	}
	e := Event{Name: row.Item.ToolName, Source: d.Description, Text: strings.TrimSpace(d.Output)}
	switch e.Name {
	case "session_errored", "session_question", "session_reply", "session_message":
		e.Preview = eventPreview(e.Text, d.SubAgentID)
	}
	return e, true
}

// eventPreview skips the opening line that only names the session, and the tags around what the session said.
func eventPreview(text, sessionID string) string {
	rem := text
	for i := 0; ; i++ {
		var line string
		nl := strings.IndexByte(rem, '\n')
		if nl < 0 {
			line = rem
		} else {
			line = rem[:nl]
		}
		line = strings.TrimSpace(line)
		skipSessionHeader := i == 0 && sessionID != "" &&
			len(line) > len("Session ")+len(sessionID) &&
			strings.HasPrefix(line, "Session ") &&
			line[len("Session "):len("Session ")+len(sessionID)] == sessionID &&
			line[len("Session ")+len(sessionID)] == ' '
		if line != "" && line[0] != '<' && !skipSessionHeader {
			return strings.TrimPrefix(line, "Error: ")
		}
		if nl < 0 {
			return ""
		}
		rem = rem[nl+1:]
	}
}
