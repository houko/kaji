package chatview

import (
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Event is something the daemon told the agent about: another agent finishing or asking, or a lock changing hands.
type Event struct {
	// Name is the row's tool name, as agent_finished.
	Name string
	// Source names who or what it is about: an agent's title, a lock or a plugin.
	Source string
	// Text is the message the agent received, and Preview its first line that says more than Name and Source do, for the events that need a look: a failure, a question and a message.
	Text, Preview string
}

// EventOf reads the event row shows. It is false for a tool call of the agent's own.
func EventOf(row protocol.TimelineRow) (Event, bool) {
	d := row.Item.Detail
	if row.Item.Type != protocol.TimelineToolCall || d == nil || !strings.HasPrefix(row.Item.CallID, "kaji-agent-message:") {
		return Event{}, false
	}
	e := Event{Name: row.Item.ToolName, Source: d.Description, Text: strings.TrimSpace(d.Output)}
	switch e.Name {
	case "agent_errored", "agent_question", "agent_reply", "agent_message":
		e.Preview = eventPreview(e.Text, d.SubAgentID)
	}
	return e, true
}

// eventPreview skips the opening line that only names the agent, and the tags around what the agent said.
func eventPreview(text, agentID string) string {
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "<") || i == 0 && agentID != "" && strings.HasPrefix(line, "Agent "+agentID+" ") {
			continue
		}
		return strings.TrimPrefix(line, "Error: ")
	}
	return ""
}
