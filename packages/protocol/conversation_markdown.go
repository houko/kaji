package protocol

import "strings"

// ConversationMarkdown formats a session's timeline rows into Markdown, or "" when there are none.
func ConversationMarkdown(session SessionSnapshot, rows []TimelineRow) string {
	if len(rows) == 0 {
		return ""
	}
	est := len(session.Title) + len(session.Provider) + 8
	for i := range rows {
		it := &rows[i].Item
		switch it.Type {
		case TimelineUserMessage:
			est += len("## User\n\n\n\n") + len(it.Text)
		case TimelineAssistantMessage:
			est += len("## Assistant\n\n\n\n") + len(it.Text)
		case TimelineToolCall:
			est += len("> Tool `` ()\n\n") + len(it.ToolName) + len(it.ToolStatus)
		}
	}
	var b strings.Builder
	b.Grow(est)
	b.WriteString("# ")
	b.WriteString(session.Title)
	b.WriteString(" (")
	b.WriteString(session.Provider)
	b.WriteString(")\n\n")
	for i := range rows {
		it := &rows[i].Item
		switch it.Type {
		case TimelineUserMessage:
			b.WriteString("## User\n\n")
			b.WriteString(it.Text)
			b.WriteString("\n\n")
		case TimelineAssistantMessage:
			b.WriteString("## Assistant\n\n")
			b.WriteString(it.Text)
			b.WriteString("\n\n")
		case TimelineToolCall:
			b.WriteString("> Tool `")
			b.WriteString(it.ToolName)
			b.WriteString("` (")
			b.WriteString(string(it.ToolStatus))
			b.WriteString(")\n\n")
		}
	}
	return b.String()
}
