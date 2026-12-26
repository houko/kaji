//go:build !js

package session

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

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
	workState := planWorkState(rows, budget/4)
	const (
		wrapOpen  = "<chat-history-summary>\n"
		wrapMid   = "\n\n"
		wrapClose = "\n</chat-history-summary>"
	)
	wrapOverhead := len(wrapOpen) + len(opts.Header) + len(wrapMid) + len(wrapClose)
	bodyBudget := budget - wrapOverhead
	if workState.totalBytes > 0 {
		bodyBudget -= workState.totalBytes + 2
	}
	return buildWrappedHandoff(scope, opts, bodyBudget, &workState)
}

// hasHandoffEntry reports whether handoffEntryText(item) would return a non-empty string, without allocating.
func hasHandoffEntry(item protocol.TimelineItem) bool {
	switch item.Type {
	case protocol.TimelineUserMessage:
		return len(item.Attachments) > 0 || hasNonSpace(item.Text)
	case protocol.TimelineAssistantMessage:
		return hasNonSpace(item.Text)
	case protocol.TimelineToolCall, protocol.TimelineTurnInterrupted:
		return true
	case protocol.TimelineError:
		return hasNonSpace(item.Text)
	case protocol.TimelineTurnInterrupted:
		return true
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

func isCollapsedASCII(s string) bool {
	n := len(s)
	if n == 0 {
		return true
	}
	prevSpace := true
	for i := range n {
		b := s[i]
		if b >= 0x80 {
			return false
		}
		if b == ' ' {
			if prevSpace {
				return false
			}
			prevSpace = true
		} else if b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f' {
			return false
		} else {
			prevSpace = false
		}
	}
	return !prevSpace
}

func intDecimalLen(v int) int {
	n := 1
	if v < 0 {
		n++
		if v == -1<<63 {
			return 20
		}
		v = -v
	}
	for v >= 10 {
		v /= 10
		n++
	}
	return n
}

func int64DecimalLen(v int64) int {
	n := 1
	if v < 0 {
		n++
		if v == -1<<63 {
			return 20
		}
		v = -v
	}
	for v >= 10 {
		v /= 10
		n++
	}
	return n
}

func toolOutcomeParts(item *protocol.TimelineItem) (label string, hasExit bool, exitVal int) {
	if item.Detail != nil && item.Detail.ExitCode != nil {
		return "", true, *item.Detail.ExitCode
	}
	switch item.ToolStatus {
	case protocol.ToolCallFailed:
		return "failed", false, 0
	case protocol.ToolCallCanceled:
		return "canceled", false, 0
	case protocol.ToolCallRunning, protocol.ToolCallWaiting:
		return "interrupted", false, 0
	}
	return "ok", false, 0
}

func toolOutcomeLen(label string, hasExit bool, exitVal int) int {
	if hasExit {
		return len("exit ") + intDecimalLen(exitVal)
	}
	return len(label)
}

func writeToolOutcome(b *strings.Builder, label string, hasExit bool, exitVal int) {
	if hasExit {
		var numBuf [24]byte
		b.WriteString("exit ")
		b.Write(strconv.AppendInt(numBuf[:0], int64(exitVal), 10))
		return
	}
	b.WriteString(label)
}

// measureHandoffEntry computes the exact byte length of handoffEntryText(item) without allocating
// for the common item kinds; rare or messy-whitespace items return their preformatted string in cached.
func measureHandoffEntry(item *protocol.TimelineItem) (n int, cached string, ok bool) {
	switch item.Type {
	case protocol.TimelineUserMessage:
		if len(item.Attachments) == 0 {
			text := strings.TrimSpace(item.Text)
			if text == "" {
				return 0, "", false
			}
			return len("[User] ") + len(text), "", true
		}
		s := handoffEntryText(*item)
		return len(s), s, s != ""
	case protocol.TimelineAssistantMessage:
		text := strings.TrimSpace(item.Text)
		if text == "" {
			return 0, "", false
		}
		if item.Streaming {
			return len("[Assistant, interrupted] ") + len(text), "", true
		}
		return len("[Assistant] ") + len(text), "", true
	case protocol.TimelineToolCall:
		name := item.ToolName
		if name == "" {
			name = "Tool"
		}
		var summary string
		if item.Detail != nil {
			switch {
			case item.Detail.Command != "":
				summary = item.Detail.Command
			case item.Detail.FilePath != "":
				summary = item.Detail.FilePath
			}
		}
		if !isCollapsedASCII(summary) {
			s := handoffEntryText(*item)
			return len(s), s, s != ""
		}
		var baseLen int
		if summary == "" {
			baseLen = len(name) + 2 // "[" + name + "]"
		} else {
			sumLen := len(summary)
			if sumLen > maxToolSummaryChars {
				sumLen = len(truncateRunes(summary, maxToolSummaryChars-3)) + 3
			}
			baseLen = len(name) + 3 + sumLen // "[" + name + "] " + summary
		}
		label, hasExit, exitVal := toolOutcomeParts(item)
		if hasExit || (label != "" && label != "ok") {
			baseLen += 3 + toolOutcomeLen(label, hasExit, exitVal) // " (" + outcome + ")"
		}
		return baseLen, "", true
	case protocol.TimelineTurnInterrupted:
		return len("[Interrupted] ") + len(item.Text), "", true
	default:
		// handoffEntryText decides which other rows a handoff has, so that a kind it learns is not missing here.
		s := handoffEntryText(*item)
		return len(s), s, s != ""
	}
}

// writeMeasuredHandoffEntry writes the exact text measured by measureHandoffEntry directly into b.
func writeMeasuredHandoffEntry(b *strings.Builder, item *protocol.TimelineItem, cached string) {
	if cached != "" {
		b.WriteString(cached)
		return
	}
	switch item.Type {
	case protocol.TimelineUserMessage:
		b.WriteString("[User] ")
		b.WriteString(strings.TrimSpace(item.Text))
	case protocol.TimelineAssistantMessage:
		if item.Streaming {
			b.WriteString("[Assistant, interrupted] ")
		} else {
			b.WriteString("[Assistant] ")
		}
		b.WriteString(strings.TrimSpace(item.Text))
	case protocol.TimelineToolCall:
		name := item.ToolName
		if name == "" {
			name = "Tool"
		}
		var summary string
		if item.Detail != nil {
			switch {
			case item.Detail.Command != "":
				summary = item.Detail.Command
			case item.Detail.FilePath != "":
				summary = item.Detail.FilePath
			}
		}
		b.WriteByte('[')
		b.WriteString(name)
		b.WriteByte(']')
		if summary != "" {
			b.WriteByte(' ')
			if len(summary) > maxToolSummaryChars {
				b.WriteString(truncateRunes(summary, maxToolSummaryChars-3))
				b.WriteString("...")
			} else {
				b.WriteString(summary)
			}
		}
		label, hasExit, exitVal := toolOutcomeParts(item)
		if hasExit || (label != "" && label != "ok") {
			b.WriteString(" (")
			writeToolOutcome(b, label, hasExit, exitVal)
			b.WriteByte(')')
		}
	case protocol.TimelineTurnInterrupted:
		b.WriteString("[Interrupted] ")
		b.WriteString(item.Text)
	}
}

type handoffEntryMeta struct {
	scopeIdx int32
	rawLen   int32
	cached   string
}

var handoffMetaPool = sync.Pool{
	New: func() any {
		s := make([]handoffEntryMeta, 0, 1024)
		return &s
	},
}

// buildWrappedHandoff lazily measures only the rows that fit inside budget (the pinned first user message
// and the newest tail rows), writing the complete <chat-history-summary> block in a single strings.Builder
// without intermediate per-entry or workState string allocations.
func buildWrappedHandoff(scope []protocol.TimelineRow, opts ContextHandoffOptions, budget int, workState *workStatePlan) string {
	const (
		wrapOpen  = "<chat-history-summary>\n"
		wrapMid   = "\n\n"
		wrapClose = "\n</chat-history-summary>\n\n"
	)
	wrapExtra := len(wrapOpen) + len(opts.Header) + len(wrapMid) + len(wrapClose)
	if workState.totalBytes > 0 {
		wrapExtra += 2 + workState.totalBytes
	}

	// Walk newest-first while entries could still all fit unclipped within budget.
	metaPtr := handoffMetaPool.Get().(*[]handoffEntryMeta)
	tail := (*metaPtr)[:0]
	defer func() {
		clear(tail)
		if cap(tail) <= 8192 {
			*metaPtr = tail[:0]
			handoffMetaPool.Put(metaPtr)
		}
	}()
	unclippedTotal := -1
	fitsAll := true
	scanIdx := len(scope) - 1
	for scanIdx >= 0 {
		r := &scope[scanIdx]
		if n, cached, ok := measureHandoffEntry(&r.Item); ok {
			tail = append(tail, handoffEntryMeta{scopeIdx: int32(scanIdx), rawLen: int32(n), cached: cached})
			unclippedTotal += n + 1
			if unclippedTotal > budget {
				fitsAll = false
				scanIdx--
				break
			}
		}
		scanIdx--
	}

	if fitsAll {
		// Every entry in scope fits unclipped: write directly in chronological order inside the wrapper.
		var b strings.Builder
		b.Grow(max(unclippedTotal, 0) + wrapExtra)
		b.WriteString(wrapOpen)
		b.WriteString(opts.Header)
		b.WriteString(wrapMid)
		for i := len(tail) - 1; i >= 0; i-- {
			if i < len(tail)-1 {
				b.WriteByte('\n')
			}
			e := &tail[i]
			writeMeasuredHandoffEntry(&b, &scope[e.scopeIdx].Item, e.cached)
		}
		if workState.totalBytes > 0 {
			b.WriteString("\n\n")
			workState.writeTo(&b)
		}
		b.WriteString(wrapClose)
		return b.String()
	}

	// Exceeded budget: pin the first user message in HandoffFull mode, then fill newest-first up to remaining.
	pinnedIdx := -1
	pinnedLen := 0
	var pinnedCached string
	if opts.Mode == HandoffFull {
		for i := range scope {
			if scope[i].Item.Type != protocol.TimelineUserMessage {
				continue
			}
			if n, cached, ok := measureHandoffEntry(&scope[i].Item); ok {
				if cached != "" && !strings.HasPrefix(cached, "[User] ") {
					continue
				}
				pinnedIdx = i
				if n > budget/4 {
					rawText := cached
					if rawText == "" {
						rawText = handoffEntryText(scope[i].Item)
					}
					pinnedCached = clipMiddle(rawText, budget/4)
					pinnedLen = len(pinnedCached)
				} else {
					pinnedCached = cached
					pinnedLen = n
				}
				break
			}
		}
	}

	remaining := budget - handoffMarkerReserve - len(opts.SessionID)
	if pinnedIdx >= 0 {
		remaining -= pinnedLen + 1
	}
	// A single huge message must not starve everything older than it.
	perEntry := max(remaining/2, len(chatHistoryTruncated)+2)

	// kept reuses tail's backing slice in place because each step reads tail[i] and writes at keptLen <= i.
	keptLen := 0
	oldestKeptIdx := len(scope)
	stopped := false
	take := func(scopeIdx, rawLen int, cached string) bool {
		if scopeIdx == pinnedIdx {
			return true
		}
		entryLen := rawLen
		entryCached := cached
		if rawLen > perEntry {
			rawText := cached
			if rawText == "" {
				rawText = handoffEntryText(scope[scopeIdx].Item)
			}
			entryCached = clipMiddle(rawText, perEntry)
			entryLen = len(entryCached)
		}
		size := entryLen + 1
		if size > remaining {
			if keptLen == 0 && remaining > len(chatHistoryTruncated)+2 {
				rawText := cached
				if rawText == "" {
					rawText = handoffEntryText(scope[scopeIdx].Item)
				}
				clipped := clipMiddle(rawText, remaining-1)
				m := handoffEntryMeta{scopeIdx: int32(scopeIdx), rawLen: int32(len(clipped)), cached: clipped}
				if keptLen < len(tail) {
					tail[keptLen] = m
				} else {
					tail = append(tail, m)
				}
				keptLen++
				oldestKeptIdx = scopeIdx
			}
			stopped = true
			return false
		}
		m := handoffEntryMeta{scopeIdx: int32(scopeIdx), rawLen: int32(entryLen), cached: entryCached}
		if keptLen < len(tail) {
			tail[keptLen] = m
		} else {
			tail = append(tail, m)
		}
		keptLen++
		oldestKeptIdx = scopeIdx
		remaining -= size
		return true
	}

	// First consume entries already measured during the fits-all probe.
	tailCount := len(tail)
	for i := range tailCount {
		e := tail[i]
		if !take(int(e.scopeIdx), int(e.rawLen), e.cached) {
			break
		}
	}
	// If clipping freed room for older entries, continue walking backwards lazily.
	for !stopped && scanIdx >= 0 {
		if scanIdx != pinnedIdx {
			if n, cached, ok := measureHandoffEntry(&scope[scanIdx].Item); ok {
				if !take(scanIdx, n, cached) {
					break
				}
			}
		}
		scanIdx--
	}
	kept := tail[:keptLen]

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
	noteLen := 0
	if omittedCount > 0 {
		noteLen = omissionNoteLen(opts.SessionID, omittedCount, firstOmittedSeq, lastOmittedSeq)
		if noteLen < 0 {
			// Fallback when sessionID requires Go %q escaping.
			note = omissionNoteRange(opts.SessionID, omittedCount, firstOmittedSeq, lastOmittedSeq)
			noteLen = len(note)
		}
	}

	outLen := wrapExtra
	count := 0
	if pinnedIdx >= 0 {
		outLen += pinnedLen
		count++
	}
	if omittedCount > 0 {
		outLen += noteLen
		count++
	}
	for i := range kept {
		outLen += int(kept[i].rawLen)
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
	if pinnedIdx >= 0 {
		writeMeasuredHandoffEntry(&b, &scope[pinnedIdx].Item, pinnedCached)
		wrote = true
	}
	if omittedCount > 0 {
		if wrote {
			b.WriteByte('\n')
		}
		if note != "" {
			b.WriteString(note)
		} else {
			writeOmissionNote(&b, opts.SessionID, omittedCount, firstOmittedSeq, lastOmittedSeq)
		}
		wrote = true
	}
	for i := len(kept) - 1; i >= 0; i-- {
		if wrote {
			b.WriteByte('\n')
		}
		e := &kept[i]
		writeMeasuredHandoffEntry(&b, &scope[e.scopeIdx].Item, e.cached)
		wrote = true
	}
	if workState.totalBytes > 0 {
		b.WriteString("\n\n")
		workState.writeTo(&b)
	}
	b.WriteString(wrapClose)
	return b.String()
}

func isPlainQuotedASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

func omissionNoteLen(sessionID string, count int, from, to int64) int {
	n := len("[Omitted ") + intDecimalLen(count) + len(" earlier items (seq ") + int64DecimalLen(from) + 1 + int64DecimalLen(to) + len(").")
	if sessionID == "" {
		return n + 1
	}
	if !isPlainQuotedASCII(sessionID) {
		return -1
	}
	return n + len(` Call the get_session_activity tool with sessionId "`) + len(sessionID) +
		len(`", sinceSeq `) + int64DecimalLen(from) + len(" and untilSeq ") + int64DecimalLen(to) + len(" to read them.]")
}

func writeOmissionNote(b *strings.Builder, sessionID string, count int, from, to int64) {
	var numBuf [24]byte
	b.WriteString("[Omitted ")
	b.Write(strconv.AppendInt(numBuf[:0], int64(count), 10))
	b.WriteString(" earlier items (seq ")
	b.Write(strconv.AppendInt(numBuf[:0], from, 10))
	b.WriteByte('-')
	b.Write(strconv.AppendInt(numBuf[:0], to, 10))
	b.WriteString(").")
	if sessionID == "" {
		b.WriteByte(']')
		return
	}
	b.WriteString(` Call the get_session_activity tool with sessionId "`)
	b.WriteString(sessionID)
	b.WriteString(`", sinceSeq `)
	b.Write(strconv.AppendInt(numBuf[:0], from, 10))
	b.WriteString(" and untilSeq ")
	b.Write(strconv.AppendInt(numBuf[:0], to, 10))
	b.WriteString(" to read them.]")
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

// smallStrHash hashes s quickly (mixing length, head, and tail bytes so long common-prefix paths hash distinctly).
func smallStrHash(s string) uint32 {
	n := len(s)
	h := uint32(2166136261) ^ uint32(n)
	if n <= 16 {
		for i := range n {
			h ^= uint32(s[i])
			h *= 16777619
		}
		return h
	}
	for i := range 6 {
		h ^= uint32(s[i])
		h *= 16777619
	}
	for i := n - 10; i < n; i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

// smallStrSet is a stack-allocated 64-slot open-addressed set storing 1-based indices into a backing slice
// of at most 30 unique strings (load factor < 0.47), avoiding map heap allocations in handoffWorkState.
type smallStrSet struct {
	slots [64]int8
}

func (s *smallStrSet) add(keys []string, key string, newIdx int) bool {
	slot := smallStrHash(key) & 63
	for {
		v := s.slots[slot]
		if v == 0 {
			s.slots[slot] = int8(newIdx + 1)
			return true
		}
		if keys[v-1] == key {
			return false
		}
		slot = (slot + 1) & 63
	}
}

type workStateCmdFact struct {
	display string
	label   string
	hasExit bool
	exitVal int
	lineLen int
}

type workStatePlan struct {
	files      [maxWorkStateFiles]string
	fileCount  int
	cmds       [maxWorkStateCommands]workStateCmdFact
	cmdCount   int
	totalBytes int
}

const (
	workStateTitle         = "Work state:"
	workStateFilesTitle    = "\nChanged files:"
	workStateCommandsTitle = "\nCommands run:"
)

func planWorkState(rows []protocol.TimelineRow, budget int) workStatePlan {
	var plan workStatePlan
	var seenFiles, seenCommands smallStrSet
	var rawFiles [maxWorkStateFiles]string
	var rawCmds [maxWorkStateCommands]string
	var fileLens [maxWorkStateFiles]int
	fileFound := 0
	cmdFound := 0

	// Walk newest-first so we collect deduplicated entries already in descending order and stop once both caps are full.
	for i := len(rows) - 1; i >= 0; i-- {
		if fileFound >= maxWorkStateFiles && cmdFound >= maxWorkStateCommands {
			break
		}
		r := &rows[i]
		d := r.Item.Detail
		if r.Item.Type != protocol.TimelineToolCall || d == nil {
			continue
		}
		if fileFound < maxWorkStateFiles && d.FilePath != "" && (d.Type == protocol.ToolDetailEdit || d.Type == protocol.ToolDetailWrite) && r.Item.ToolStatus != protocol.ToolCallFailed && r.Item.ToolStatus != protocol.ToolCallCanceled {
			if seenFiles.add(rawFiles[:fileFound], d.FilePath, fileFound) {
				rawFiles[fileFound] = d.FilePath
				trunc := truncateRunes(d.FilePath, maxToolSummaryChars)
				plan.files[fileFound] = trunc
				fileLens[fileFound] = 2 + len(trunc) // "- " + trunc
				fileFound++
			}
		}
		if cmdFound < maxWorkStateCommands && d.Command != "" {
			if cmd := collapseSpaces(d.Command); cmd != "" {
				if seenCommands.add(rawCmds[:cmdFound], cmd, cmdFound) {
					rawCmds[cmdFound] = cmd
					display := cmd
					if len(display) > maxToolSummaryChars {
						display = clipMiddle(cmd, maxToolSummaryChars)
					}
					label, hasExit, exitVal := toolOutcomeParts(&r.Item)
					plan.cmds[cmdFound] = workStateCmdFact{
						display: display,
						label:   label,
						hasExit: hasExit,
						exitVal: exitVal,
						lineLen: 2 + len(display) + 2 + toolOutcomeLen(label, hasExit, exitVal) + 1, // "- " + display + " (" + outcome + ")"
					}
					cmdFound++
				}
			}
		}
	}
	if fileFound == 0 && cmdFound == 0 {
		return plan
	}

	remaining := budget - len(workStateTitle) - len(workStateFilesTitle) - len(workStateCommandsTitle)
	fileBytes := 0
	for i := range fileFound {
		need := fileLens[i] + 1
		if need > remaining {
			break
		}
		plan.fileCount++
		fileBytes += need
		remaining -= need
	}
	cmdBytes := 0
	for i := range cmdFound {
		need := plan.cmds[i].lineLen + 1
		if need > remaining {
			break
		}
		plan.cmdCount++
		cmdBytes += need
		remaining -= need
	}
	if plan.fileCount == 0 && plan.cmdCount == 0 {
		return plan
	}
	plan.totalBytes = len(workStateTitle)
	if plan.fileCount > 0 {
		plan.totalBytes += len(workStateFilesTitle) + fileBytes
	}
	if plan.cmdCount > 0 {
		plan.totalBytes += len(workStateCommandsTitle) + cmdBytes
	}
	return plan
}

func (p *workStatePlan) writeTo(b *strings.Builder) {
	if p.totalBytes == 0 {
		return
	}
	b.WriteString(workStateTitle)
	if p.fileCount > 0 {
		b.WriteString(workStateFilesTitle)
		for i := p.fileCount - 1; i >= 0; i-- {
			b.WriteString("\n- ")
			b.WriteString(p.files[i])
		}
	}
	if p.cmdCount > 0 {
		b.WriteString(workStateCommandsTitle)
		for i := p.cmdCount - 1; i >= 0; i-- {
			c := &p.cmds[i]
			b.WriteString("\n- ")
			b.WriteString(c.display)
			b.WriteString(" (")
			writeToolOutcome(b, c.label, c.hasExit, c.exitVal)
			b.WriteByte(')')
		}
	}
}

// handoffWorkState lists the files changed and commands run in rows, deduplicated and newest kept when over the caps or budget bytes, in the order they last happened.
func handoffWorkState(rows []protocol.TimelineRow, budget int) string {
	plan := planWorkState(rows, budget)
	if plan.totalBytes == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(plan.totalBytes)
	plan.writeTo(&b)
	return b.String()
}
