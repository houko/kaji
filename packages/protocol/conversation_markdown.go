package protocol

import (
	"fmt"
	"strings"
)

// ConversationMarkdown formats a session's timeline rows into Markdown, or "" when there are none.
func ConversationMarkdown(session SessionSnapshot, rows []TimelineRow) string {
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s (%s)\n\n", session.Title, session.Provider)
	for _, r := range rows {
		switch r.Item.Type {
		case TimelineUserMessage:
			fmt.Fprintf(&b, "## User\n\n%s\n\n", r.Item.Text)
		case TimelineAssistantMessage:
			fmt.Fprintf(&b, "## Assistant\n\n%s\n\n", r.Item.Text)
		case TimelineToolCall:
			fmt.Fprintf(&b, "> Tool `%s` (%s)\n\n", r.Item.ToolName, r.Item.ToolStatus)
		}
	}
	return b.String()
}
