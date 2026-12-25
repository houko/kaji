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
	if len(scope) == 0 {
		return ""
	}

	// Quick check whether any row in scope produces a handoff entry before computing workState.
	hasAny := false
	for i := len(scope) - 1; i >= 0; i-- {
		if hasHandoffEntry(scope[i].Item) {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return ""
	}

	// The work state always covers the whole timeline, so a resumed session also learns what it did before it was parked.
	workState := handoffWorkState(rows, budget/4)
	const (
		wrapOpen  = "<chat-history-summary>\n"
		wrapMid   = "\n\n"
		wrapClose = "\n</chat-history-summary>"
	)
	wrapOverhead := len(wrapOpen) + len(opts.Header) + len(wrapMid) + len(wrapClose)
	bodyBudget := budget - wrapOverhead
	if workState != "" {
		bodyBudget -= len(workState) + 2
	}
	return buildWrappedHandoff(scope, opts, bodyBudget, workState)
}

// hasHandoffEntry reports whether handoffEntryText(item) would return a non-empty string, without allocating.
func hasHandoffEntry(item protocol.TimelineItem) bool {
	switch item.Type {
	case protocol.TimelineUserMessage:
		return len(item.Attachments) > 0 || hasNonSpace(item.Text)
	case protocol.TimelineAssistantMessage:
		return hasNonSpace(item.Text)
	case protocol.TimelineToolCall:
		return true
	case protocol.TimelineError:
		return hasNonSpace(item.Text)
	case protocol.TimelineGoalTurn, protocol.TimelineGoalAchieved:
		return item.Goal != nil
	}
	return false
}

func hasNonSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 0x80 {
			return strings.TrimSpace(s[i:]) != ""
		}
		if b != ' ' && b != '\t' && b != '\n' && b != '\r' && b != '\v' && b != '\f' {
			return true
		}
	}
	return false
}

// buildWrappedHandoff lazily formats only the rows that fit inside budget (the pinned first user message
// and the newest tail rows), writing the complete <chat-history-summary> block in a single strings.Builder
// to avoid intermediate body/workState/wrapper string copies.
func buildWrappedHandoff(scope []protocol.TimelineRow, opts ContextHandoffOptions, budget int, workState string) string {
	type indexedEntry struct {
		scopeIdx int
		seq      int64
		text     string
	}
	const (
		wrapOpen  = "<chat-history-summary>\n"
		wrapMid   = "\n\n"
		wrapClose = "\n</chat-history-summary>\n\n"
	)
	wrapExtra := len(wrapOpen) + len(opts.Header) + len(wrapMid) + len(wrapClose)
	if workState != "" {
		wrapExtra += 2 + len(workState)
	}

	// Walk newest-first while entries could still all fit unclipped within budget.
	tail := make([]indexedEntry, 0, min(len(scope), 128))
	unclippedTotal := -1
	fitsAll := true
	scanIdx := len(scope) - 1
	for scanIdx >= 0 {
		r := &scope[scanIdx]
		if text := handoffEntryText(r.Item); text != "" {
			tail = append(tail, indexedEntry{scopeIdx: scanIdx, seq: r.Sequence, text: text})
			unclippedTotal += len(text) + 1
			if unclippedTotal > budget {
				fitsAll = false
				scanIdx--
				break
			}
		}
		scanIdx--
	}

	if fitsAll {
		// Every entry in scope fits unclipped: join in chronological order directly inside the wrapper.
		var b strings.Builder
		b.Grow(max(unclippedTotal, 0) + wrapExtra)
		b.WriteString(wrapOpen)
		b.WriteString(opts.Header)
		b.WriteString(wrapMid)
		for i := len(tail) - 1; i >= 0; i-- {
			if i < len(tail)-1 {
				b.WriteByte('\n')
			}
			b.WriteString(tail[i].text)
		}
		if workState != "" {
			b.WriteString("\n\n")
			b.WriteString(workState)
		}
		b.WriteString(wrapClose)
		return b.String()
	}

	// Exceeded budget: pin the first user message in HandoffFull mode, then fill newest-first up to remaining.
	pinnedIdx := -1
	var pinnedText string
	if opts.Mode == HandoffFull {
		for i := range scope {
			if scope[i].Item.Type != protocol.TimelineUserMessage {
				continue
			}
			if text := handoffEntryText(scope[i].Item); strings.HasPrefix(text, "[User] ") {
				pinnedIdx = i
				pinnedText = clipMiddle(text, budget/4)
				break
			}
		}
	}

	remaining := budget - handoffMarkerReserve - len(opts.SessionID)
	if pinnedIdx >= 0 {
		remaining -= len(pinnedText) + 1
	}
	// A single huge message must not starve everything older than it.
	perEntry := max(remaining/2, len(chatHistoryTruncated)+2)

	kept := make([]string, 0, len(tail))
	oldestKeptIdx := len(scope)
	stopped := false
	take := func(scopeIdx int, rawText string) bool {
		if scopeIdx == pinnedIdx {
			return true
		}
		text := clipMiddle(rawText, perEntry)
		size := len(text) + 1
		if size > remaining {
			if len(kept) == 0 && remaining > len(chatHistoryTruncated)+2 {
				kept = append(kept, clipMiddle(rawText, remaining-1))
				oldestKeptIdx = scopeIdx
			}
			stopped = true
			return false
		}
		kept = append(kept, text)
		oldestKeptIdx = scopeIdx
		remaining -= size
		return true
	}

	// First consume entries already formatted during the fits-all probe.
	for _, e := range tail {
		if !take(e.scopeIdx, e.text) {
			break
		}
	}
	// If clipping freed room for older entries, continue walking backwards lazily.
	for !stopped && scanIdx >= 0 {
		if scanIdx != pinnedIdx {
			if text := handoffEntryText(scope[scanIdx].Item); text != "" {
				if !take(scanIdx, text) {
					break
				}
			}
		}
		scanIdx--
	}

	// Count omitted entries strictly before oldestKeptIdx (excluding pinnedIdx) without formatting their text.
	omittedCount := 0
	var firstOmittedSeq, lastOmittedSeq int64
	for i := 0; i < oldestKeptIdx; i++ {
		if i == pinnedIdx {
			continue
		}
		if hasHandoffEntry(scope[i].Item) {
			if omittedCount == 0 {
				firstOmittedSeq = scope[i].Sequence
			}
			lastOmittedSeq = scope[i].Sequence
			omittedCount++
		}
	}

	var note string
	if omittedCount > 0 {
		note = omissionNoteRange(opts.SessionID, omittedCount, firstOmittedSeq, lastOmittedSeq)
	}

	outLen := wrapExtra
	count := 0
	if pinnedIdx >= 0 {
		outLen += len(pinnedText)
		count++
	}
	if note != "" {
		outLen += len(note)
		count++
	}
	for _, s := range kept {
		outLen += len(s)
		count++
	}
	if count > 1 {
		outLen += count - 1
	}

	var b strings.Builder
	b.Grow(outLen)
	b.WriteString(wrapOpen)
	b.WriteString(opts.Header)
	b.WriteString(wrapMid)
	wrote := false
	writeLine := func(s string) {
		if wrote {
			b.WriteByte('\n')
		}
		b.WriteString(s)
		wrote = true
	}
	if pinnedIdx >= 0 {
		writeLine(pinnedText)
	}
	if note != "" {
		writeLine(note)
	}
	for i := len(kept) - 1; i >= 0; i-- {
		writeLine(kept[i])
	}
	if workState != "" {
		b.WriteString("\n\n")
		b.WriteString(workState)
	}
	b.WriteString(wrapClose)
	return b.String()
}

func omissionNoteRange(sessionID string, count int, from, to int64) string {
	note := fmt.Sprintf("[Omitted %d earlier items (seq %d-%d).", count, from, to)
	if sessionID == "" {
		return note + "]"
	}
	return note + fmt.Sprintf(" Call the get_session_activity tool with sessionId %q, sinceSeq %d and untilSeq %d to read them.]", sessionID, from, to)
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
		r := &rows[i]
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
	take := func(facts []string) ([]string, int) {
		n := 0
		bytesLen := 0
		for _, line := range facts {
			if len(line)+1 > remaining {
				break
			}
			n++
			bytesLen += len(line) + 1
			remaining -= len(line) + 1
		}
		return facts[:n], bytesLen
	}
	fileLines, fileBytes := take(fileFacts)
	commandLines, cmdBytes := take(commandFacts)
	if len(fileLines) == 0 && len(commandLines) == 0 {
		return ""
	}
	totalLen := len(title)
	if len(fileLines) > 0 {
		totalLen += len(filesTitle) + fileBytes
	}
	if len(commandLines) > 0 {
		totalLen += len(commandsTitle) + cmdBytes
	}
	var b strings.Builder
	b.Grow(totalLen)
	b.WriteString(title)
	if len(fileLines) > 0 {
		b.WriteString(filesTitle)
		for i := len(fileLines) - 1; i >= 0; i-- {
			b.WriteByte('\n')
			b.WriteString(fileLines[i])
		}
	}
	if len(commandLines) > 0 {
		b.WriteString(commandsTitle)
		for i := len(commandLines) - 1; i >= 0; i-- {
			b.WriteByte('\n')
			b.WriteString(commandLines[i])
		}
	}
	return b.String()
}
