//go:build !js

package session

import (
	"fmt"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ContextHandoffMode selects how much of a conversation a context handoff covers.
type ContextHandoffMode int

const (
	// HandoffFull hands a new provider session the whole conversation: the original request, the newest turns that fit the budget and the work state.
	HandoffFull ContextHandoffMode = iota
	// HandoffDelta hands a resumed parked session only the rows after SinceSeq, which it missed while another provider worked.
	HandoffDelta
)

// ContextHandoffOptions configures BuildContextHandoff.
type ContextHandoffOptions struct {
	// SessionID is named in the omission note, so the receiving session can read omitted rows with get_session_activity.
	SessionID    string
	BudgetTokens int
	Mode         ContextHandoffMode
	// SinceSeq is the last row a resumed session saw; HandoffDelta covers only later rows.
	SinceSeq int64
	// Header is the first paragraph inside the <chat-history-summary> block.
	Header string
}

const (
	// handoffCharsPerToken estimates tokens from bytes, as T3 Code's context handoff does when no tokenizer is at hand.
	handoffCharsPerToken = 4
	// handoffContextShare is the part of the target model's context window a handoff may take.
	handoffContextShare = 4
	// maxHandoffAttachmentName bounds an attachment reference, so every image or file costs a small fixed amount however long its name; attachment data is never inlined.
	maxHandoffAttachmentName = 80
	maxHandoffErrorChars     = 500
	maxWorkStateFiles        = 30
	maxWorkStateCommands     = 20
	// handoffMarkerReserve is kept free for the omission note while entries are selected.
	handoffMarkerReserve = 240
)

type handoffEntry struct {
	seq  int64
	text string
}

// BuildContextHandoff formats timeline rows as the chat history a new or resumed provider session is seeded with, within opts.BudgetTokens (estimated at 4 bytes per token). A full handoff always keeps the first user message, fills the rest of the budget from the newest entry backwards and notes which rows it omitted and how to read them; tool calls become one-liners, reasoning is skipped and attachments are referenced by name. A closing work-state section lists the files changed and commands run across all rows, in either mode. It returns "" when no row is worth handing over.
func BuildContextHandoff(rows []protocol.TimelineRow, opts ContextHandoffOptions) string {
	budget := opts.BudgetTokens
	if budget <= 0 {
		budget = protocol.DefaultHandoffTokenBudget
	}
	budget *= handoffCharsPerToken

	scope := rows
	if opts.Mode == HandoffDelta {
		// Timeline rows are ascending by Sequence; skip prefix without copying.
		idx, _ := slices.BinarySearchFunc(rows, opts.SinceSeq+1, func(r protocol.TimelineRow, seq int64) int {
			switch {
			case r.Sequence < seq:
				return -1
			case r.Sequence > seq:
				return 1
			default:
				return 0
			}
		})
		scope = rows[idx:]
	}
	entries := make([]handoffEntry, 0, len(scope))
	for _, r := range scope {
		if text := handoffEntryText(r.Item); text != "" {
			entries = append(entries, handoffEntry{seq: r.Sequence, text: text})
		}
	}
	if len(entries) == 0 {
		return ""
	}

	// The work state always covers the whole timeline, so a resumed session also learns what it did before it was parked.
	workState := handoffWorkState(rows, budget/4)
	bodyBudget := budget - len(wrapChatHistory(opts.Header, ""))
	if workState != "" {
		bodyBudget -= len(workState) + 2
	}
	body := fitHandoffEntries(entries, opts, bodyBudget)
	if workState != "" {
		body += "\n\n" + workState
	}
	return wrapChatHistory(opts.Header, body) + "\n\n"
}

// fitHandoffEntries joins entries within budget bytes. A full handoff pins the first user message; the rest is filled newest first and stays contiguous, so the omitted rows form one sequence range.
func fitHandoffEntries(entries []handoffEntry, opts ContextHandoffOptions, budget int) string {
	total := -1
	for _, e := range entries {
		total += len(e.text) + 1
	}
	if total <= budget {
		return joinHandoffEntries(entries)
	}

	var pinned []handoffEntry
	rest := entries
	if opts.Mode == HandoffFull {
		for i, e := range entries {
			if strings.HasPrefix(e.text, "[User] ") {
				first := e
				first.text = clipMiddle(first.text, budget/4)
				pinned = append(pinned, first)
				if i == 0 {
					rest = entries[1:]
				} else {
					rest = make([]handoffEntry, 0, len(entries)-1)
					rest = append(rest, entries[:i]...)
					rest = append(rest, entries[i+1:]...)
				}
				break
			}
		}
	}

	remaining := budget - handoffMarkerReserve - len(opts.SessionID)
	for _, e := range pinned {
		remaining -= len(e.text) + 1
	}
	// A single huge message must not starve everything older than it.
	perEntry := max(remaining/2, len(chatHistoryTruncated)+2)
	var kept []handoffEntry
	for i := len(rest) - 1; i >= 0; i-- {
		e := rest[i]
		e.text = clipMiddle(e.text, perEntry)
		size := len(e.text) + 1
		if size > remaining {
			if len(kept) == 0 && remaining > len(chatHistoryTruncated)+2 {
				e.text = clipMiddle(e.text, remaining-1)
				kept = append(kept, e)
			}
			break
		}
		kept = append(kept, e)
		remaining -= size
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}

	omitted := rest[:len(rest)-len(kept)]
	out := append([]handoffEntry(nil), pinned...)
	if len(omitted) > 0 {
		out = append(out, handoffEntry{text: omissionNote(opts.SessionID, omitted)})
	}
	return joinHandoffEntries(append(out, kept...))
}

func omissionNote(sessionID string, omitted []handoffEntry) string {
	from, to := omitted[0].seq, omitted[len(omitted)-1].seq
	note := fmt.Sprintf("[Omitted %d earlier items (seq %d-%d).", len(omitted), from, to)
	if sessionID == "" {
		return note + "]"
	}
	return note + fmt.Sprintf(" Call the get_session_activity tool with sessionId %q, sinceSeq %d and untilSeq %d to read them.]", sessionID, from, to)
}

func joinHandoffEntries(entries []handoffEntry) string {
	texts := make([]string, len(entries))
	for i, e := range entries {
		texts[i] = e.text
	}
	return strings.Join(texts, "\n")
}

// clipMiddle shortens s to at most n bytes, keeping its head and tail around a truncation marker.
func clipMiddle(s string, n int) string {
	if len(s) <= n {
		return s
	}
	available := n - len(chatHistoryTruncated)
	if available <= 0 {
		return truncateRunes(s, n)
	}
	head := (available + 1) / 2
	return truncateRunes(s, head) + chatHistoryTruncated + tailRunes(s, available-head)
}

// handoffEntryText renders one timeline row for a handoff, or "" for rows a new session does not need (reasoning, notices, plan updates).
func handoffEntryText(item protocol.TimelineItem) string {
	switch item.Type {
	case protocol.TimelineUserMessage:
		text := strings.TrimSpace(item.Text)
		if refs := attachmentRefs(item.Attachments); refs != "" {
			text = strings.TrimSpace(text + " " + refs)
		}
		if text == "" {
			return ""
		}
		return "[User] " + text
	case protocol.TimelineAssistantMessage:
		text := strings.TrimSpace(item.Text)
		if text == "" {
			return ""
		}
		// A row still streaming belongs to a turn that was cut off; its partial output is kept and marked.
		if item.Streaming {
			return "[Assistant, interrupted] " + text
		}
		return "[Assistant] " + text
	case protocol.TimelineToolCall:
		if outcome := toolOutcome(item); outcome != "" && outcome != "ok" {
			return formatToolEntry(item) + " (" + outcome + ")"
		}
		return formatToolEntry(item)
	case protocol.TimelineError:
		if text := collapseSpaces(item.Text); text != "" {
			return "[Error] " + truncateRunes(text, maxHandoffErrorChars)
		}
	case protocol.TimelineTurnInterrupted:
		return "[Interrupted] " + item.Text
	case protocol.TimelineGoalTurn, protocol.TimelineGoalAchieved:
		return goalRowLine(item, maxHandoffErrorChars)
	}
	return ""
}

func attachmentRefs(atts []protocol.SessionAttachment) string {
	var refs []string
	for _, a := range atts {
		name := a.Name
		if name == "" {
			name = a.Path
		}
		name = truncateRunes(collapseSpaces(name), maxHandoffAttachmentName)
		kind := a.Type
		if kind == "" {
			kind = "attachment"
		}
		if name == "" {
			refs = append(refs, "["+kind+"]")
		} else {
			refs = append(refs, "["+kind+": "+name+"]")
		}
	}
	return strings.Join(refs, " ")
}

// toolOutcome summarizes how a tool call ended: its exit code when it has one, otherwise "ok", "failed", "canceled" or "interrupted".
func toolOutcome(item protocol.TimelineItem) string {
	if item.Detail != nil && item.Detail.ExitCode != nil {
		return fmt.Sprintf("exit %d", *item.Detail.ExitCode)
	}
	switch item.ToolStatus {
	case protocol.ToolCallFailed:
		return "failed"
	case protocol.ToolCallCanceled:
		return "canceled"
	case protocol.ToolCallRunning, protocol.ToolCallWaiting:
		return "interrupted"
	}
	return "ok"
}

// collapseSpaces trims and collapses runs of whitespace to single ASCII spaces, returning s without allocating when it is already normalized.
func collapseSpaces(s string) string {
	n := len(s)
	if n == 0 {
		return ""
	}
	clean := true
	prevSpace := true
	for i := range n {
		b := s[i]
		if b >= 0x80 {
			clean = false
			break
		}
		if b == ' ' {
			if prevSpace {
				clean = false
				break
			}
			prevSpace = true
		} else if b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f' {
			clean = false
			break
		} else {
			prevSpace = false
		}
	}
	if clean && !prevSpace {
		return s
	}
	return strings.Join(strings.Fields(s), " ")
}

// handoffWorkState lists the files changed and commands run in rows, deduplicated and newest kept when over the caps or budget bytes, in the order they last happened.
func handoffWorkState(rows []protocol.TimelineRow, budget int) string {
	seenFiles := make(map[string]struct{}, maxWorkStateFiles)
	seenCommands := make(map[string]struct{}, maxWorkStateCommands)
	fileFacts := make([]string, 0, maxWorkStateFiles)
	commandFacts := make([]string, 0, maxWorkStateCommands)

	// Walk newest-first so we collect deduplicated entries already in descending order and stop once both caps are full.
	for i := len(rows) - 1; i >= 0; i-- {
		if len(fileFacts) >= maxWorkStateFiles && len(commandFacts) >= maxWorkStateCommands {
			break
		}
		r := rows[i]
		d := r.Item.Detail
		if r.Item.Type != protocol.TimelineToolCall || d == nil {
			continue
		}
		if len(fileFacts) < maxWorkStateFiles && d.FilePath != "" && (d.Type == protocol.ToolDetailEdit || d.Type == protocol.ToolDetailWrite) && r.Item.ToolStatus != protocol.ToolCallFailed && r.Item.ToolStatus != protocol.ToolCallCanceled {
			if _, ok := seenFiles[d.FilePath]; !ok {
				seenFiles[d.FilePath] = struct{}{}
				fileFacts = append(fileFacts, "- "+truncateRunes(d.FilePath, maxToolSummaryChars))
			}
		}
		if len(commandFacts) < maxWorkStateCommands && d.Command != "" {
			if cmd := collapseSpaces(d.Command); cmd != "" {
				if _, ok := seenCommands[cmd]; !ok {
					seenCommands[cmd] = struct{}{}
					commandFacts = append(commandFacts, "- "+clipMiddle(cmd, maxToolSummaryChars)+" ("+toolOutcome(r.Item)+")")
				}
			}
		}
	}
	if len(fileFacts) == 0 && len(commandFacts) == 0 {
		return ""
	}

	const title = "Work state:"
	const filesTitle = "\nChanged files:"
	const commandsTitle = "\nCommands run:"
	remaining := budget - len(title) - len(filesTitle) - len(commandsTitle)
	take := func(facts []string) []string {
		var lines []string
		for _, line := range facts {
			if len(line)+1 > remaining {
				break
			}
			lines = append(lines, line)
			remaining -= len(line) + 1
		}
		for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
			lines[i], lines[j] = lines[j], lines[i]
		}
		return lines
	}
	fileLines := take(fileFacts)
	commandLines := take(commandFacts)
	if len(fileLines) == 0 && len(commandLines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(title)
	if len(fileLines) > 0 {
		b.WriteString(filesTitle + "\n" + strings.Join(fileLines, "\n"))
	}
	if len(commandLines) > 0 {
		b.WriteString(commandsTitle + "\n" + strings.Join(commandLines, "\n"))
	}
	return b.String()
}
