// Package chatview holds the presentation logic of the session chat that does not depend on the UI toolkit: folding tool calls and finished turns into summary rows, and walking the prompts already sent from an empty composer.
package chatview

import (
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Display says how much of a session's work the chat shows, as Paseo's chatDisplay setting.
type Display string

const (
	// DisplayFull shows every tool call and thought as its own row.
	DisplayFull Display = "full"
	// DisplayCollapseToolCalls folds each run of consecutive tool calls and thoughts into one summary row.
	DisplayCollapseToolCalls Display = "collapseToolCalls"
	// DisplayCollapseTurns also folds each answered turn behind a summary row under its prompt.
	DisplayCollapseTurns Display = "collapseTurns"
)

// ParseDisplay returns the display v names, DisplayCollapseTurns (Paseo's default) for anything else.
func ParseDisplay(v string) Display {
	switch Display(v) {
	case DisplayFull, DisplayCollapseToolCalls, DisplayCollapseTurns:
		return Display(v)
	}
	return DisplayCollapseTurns
}

// Summary counts what a stretch of session work did, as Paseo's OverviewSummary.
type Summary struct {
	Thoughts    int
	EditedFiles int
	Commands    int
	ReadFiles   int
	Searches    int
	OtherTools  int
	// Failed is how many of the calls counted above did not work.
	Failed int
}

// HasWork reports whether the summary counts anything but thoughts.
func (s Summary) HasWork() bool {
	return s.EditedFiles > 0 || s.Commands > 0 || s.ReadFiles > 0 || s.Searches > 0 || s.OtherTools > 0
}

// EntryKind is what an Entry shows.
type EntryKind uint8

const (
	// EntryRow is one timeline row.
	EntryRow EntryKind = iota
	// EntryToolGroup is a run of consecutive tool calls and thoughts shown as one summary row.
	EntryToolGroup
	// EntryTurnSummary is the row a folded turn leaves under its prompt.
	EntryTurnSummary
)

// Entry is one row of the projected chat.
type Entry struct {
	// Key is stable for the same row across projections: "r:<seq>" for a row, "g:<first seq>" for a group, "t:<host seq>" for a turn summary.
	Key string
	// Row is the row an EntryRow shows.
	Row protocol.TimelineRow
	// Calls are the rows an EntryToolGroup stands for, oldest first.
	Calls []protocol.TimelineRow
	// HostSeq is the sequence of the prompt a turn summary folds the work of.
	HostSeq int64
	// Summary counts the work of a group or a folded turn.
	Summary Summary
	Kind    EntryKind
	// Expanded reports whether a turn summary shows its rows beneath it.
	Expanded bool
	// Nested marks a row shown inside an expanded turn.
	Nested bool
	// Live marks the group the session works on now: the last entry of a turn that still runs, between two calls as well.
	Live bool
	// FirstReply and LastReply mark the replies that open and close what a turn shows of them: the first carries the speaker, the last the actions.
	FirstReply, LastReply bool
}

// isDeliveredPromptTool reports tool calls the daemon projects from prompts it delivered, which start a turn as a user message does (Paseo protocol/timeline-turn.ts).
func isDeliveredPromptTool(name string) bool {
	if len(name) < 9 {
		return false
	}
	switch name[0] {
	case 's':
		switch name {
		case "session_message", "session_finished", "session_errored", "session_needs_permission", "session_closed", "session_question", "session_reply":
			return true
		}
	case 'h':
		return name == "heartbeat"
	case 'l':
		return name == "lock_granted" || name == "lock_lost"
	case 'c':
		return name == "checks_failed"
	case 'p':
		return name == "plugin_continue"
	}
	return false
}

// IsTurnTrigger reports whether the row starts a turn when history has no turn IDs.
func IsTurnTrigger(r protocol.TimelineRow) bool {
	return isTurnTriggerPtr(&r)
}

func isTurnTriggerPtr(r *protocol.TimelineRow) bool {
	switch r.Item.Type {
	case protocol.TimelineUserMessage, protocol.TimelineProviderSwitch, protocol.TimelineUsageResumed, protocol.TimelineModelBackup, protocol.TimelineGoalTurn:
		return true
	case protocol.TimelineToolCall:
		return isDeliveredPromptTool(r.Item.ToolName)
	}
	return false
}

// continuesTurn follows Paseo's continuesTimelineTurn: canonical turn IDs win, else each trigger starts a turn.
func continuesTurn(prev, next protocol.TimelineRow) bool {
	return continuesTurnPtr(&prev, &next)
}

func continuesTurnPtr(prev, next *protocol.TimelineRow) bool {
	if prev.Item.TurnID != "" && next.Item.TurnID != "" {
		return prev.Item.TurnID == next.Item.TurnID
	}
	return !isTurnTriggerPtr(next)
}

func isTurnBoundary(prev, next *protocol.TimelineRow) bool {
	return prev != nil && next != nil && !continuesTurnPtr(prev, next)
}

// hiddenByApproval reports a plan tool row the plan approval card presents instead (Paseo detail-level/projection.ts visibleToolCallItems).
func hiddenByApproval(r protocol.TimelineRow) bool {
	return hiddenByApprovalPtr(&r)
}

func hiddenByApprovalPtr(r *protocol.TimelineRow) bool {
	if r.Item.Type != protocol.TimelineToolCall {
		return false
	}
	return r.Item.ToolName == "ExitPlanMode" || (r.Item.ToolName == "plan_approval" && r.Item.ToolStatus == protocol.ToolCallRunning)
}

func isSpeakTool(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "speak")
}

func isGroupable(r protocol.TimelineRow) bool {
	return isGroupablePtr(&r)
}

func isGroupablePtr(r *protocol.TimelineRow) bool {
	switch r.Item.Type {
	case protocol.TimelineReasoning:
		return true
	case protocol.TimelineToolCall:
		if isTurnTriggerPtr(r) {
			return false
		}
		if r.Item.Detail != nil && r.Item.Detail.Type == protocol.ToolDetailPlan {
			return false
		}
		return !isSpeakTool(r.Item.ToolName)
	}
	return false
}

func isRunning(r protocol.TimelineRow) bool {
	return isRunningPtr(&r)
}

func isRunningPtr(r *protocol.TimelineRow) bool {
	if r.Item.Type == protocol.TimelineReasoning {
		return r.Item.Streaming
	}
	return r.Item.ToolStatus == protocol.ToolCallRunning || r.Item.ToolStatus == protocol.ToolCallWaiting
}

// CallFailed reports a tool call that did not work, by its status or by the exit code of a command its provider reports as completed.
func CallFailed(it protocol.TimelineItem) bool { return callFailed(&it) }

func callFailed(it *protocol.TimelineItem) bool {
	switch it.ToolStatus {
	case protocol.ToolCallFailed:
		return true
	case protocol.ToolCallCompleted:
		return it.Detail != nil && it.Detail.ExitCode != nil && *it.Detail.ExitCode != 0
	}
	return false
}

func equalFoldASCIILower(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(lower); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

// isDirectSearchTool matches `(?:^|[_.:/])(?:web_search|llm_context)$` case-insensitively without regex allocation.
func isDirectSearchTool(name string) bool {
	s := name
	if len(s) > 0 && (s[0] <= ' ' || s[len(s)-1] <= ' ' || s[0] >= 0x80 || s[len(s)-1] >= 0x80) {
		s = strings.TrimSpace(s)
	}
	n := len(s)
	if n < len("web_search") {
		return false
	}
	last := s[n-1]
	if last >= 'A' && last <= 'Z' {
		last += 'a' - 'A'
	}
	var suffixLen int
	switch last {
	case 'h':
		if equalFoldASCIILower(s[n-len("web_search"):], "web_search") {
			suffixLen = len("web_search")
		} else {
			return false
		}
	case 't':
		if n >= len("llm_context") && equalFoldASCIILower(s[n-len("llm_context"):], "llm_context") {
			suffixLen = len("llm_context")
		} else {
			return false
		}
	default:
		return false
	}
	if n == suffixLen {
		return true
	}
	switch s[n-suffixLen-1] {
	case '_', '.', ':', '/':
		return true
	}
	return false
}

type smallStringSet struct {
	arr      [8]string
	n        int
	overflow map[string]struct{}
}

func (s *smallStringSet) add(v string) {
	if s.overflow != nil {
		s.overflow[v] = struct{}{}
		return
	}
	for i := 0; i < s.n; i++ {
		if s.arr[i] == v {
			return
		}
	}
	if s.n < len(s.arr) {
		s.arr[s.n] = v
		s.n++
		return
	}
	s.overflow = make(map[string]struct{}, 16)
	for i := 0; i < s.n; i++ {
		s.overflow[s.arr[i]] = struct{}{}
	}
	s.overflow[v] = struct{}{}
}

func (s *smallStringSet) len() int {
	if s.overflow != nil {
		return len(s.overflow)
	}
	return s.n
}

func accumulateSummary(c *protocol.TimelineRow, s *Summary, edited, read *smallStringSet) {
	if c.Item.Type == protocol.TimelineReasoning {
		s.Thoughts++
		return
	}
	if c.Item.Type != protocol.TimelineToolCall || isTurnTriggerPtr(c) {
		return
	}
	if callFailed(&c.Item) {
		s.Failed++
	}
	var kind protocol.ToolCallDetailType
	path := ""
	if c.Item.Detail != nil {
		kind = c.Item.Detail.Type
		path = c.Item.Detail.FilePath
	}
	switch {
	case kind == protocol.ToolDetailEdit || kind == protocol.ToolDetailWrite:
		edited.add(path)
	case kind == protocol.ToolDetailShell:
		s.Commands++
	case kind == protocol.ToolDetailRead:
		read.add(path)
	case kind == protocol.ToolDetailSearch || isDirectSearchTool(c.Item.ToolName):
		s.Searches++
	default:
		s.OtherTools++
	}
}

// Summarize counts tool calls by what they did, for any summary of a stretch of session work.
func Summarize(calls []protocol.TimelineRow) Summary {
	var s Summary
	var edited, read smallStringSet
	for i := range calls {
		accumulateSummary(&calls[i], &s, &edited, &read)
	}
	s.EditedFiles = edited.len()
	s.ReadFiles = read.len()
	return s
}

const smallKeyLimit = 4096

var (
	smallRowKeys   = buildPrefixKeys("r:", smallKeyLimit)
	smallGroupKeys = buildPrefixKeys("g:", smallKeyLimit)
	smallTurnKeys  = buildPrefixKeys("t:", smallKeyLimit)
	smallWorkKeys  = buildPrefixKeys("w:", smallKeyLimit)
	smallFileKeys  = buildPrefixKeys("f:", smallKeyLimit)
	smallAtKeys    = buildPrefixKeys("at:", smallKeyLimit)
)

func buildPrefixKeys(prefix string, n int) []string {
	var b strings.Builder
	b.Grow(n * (len(prefix) + 4))
	offsets := make([]int, n+1)
	for i := 0; i < n; i++ {
		offsets[i] = b.Len()
		b.WriteString(prefix)
		b.WriteString(strconv.Itoa(i))
	}
	offsets[n] = b.Len()
	buf := b.String()
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = buf[offsets[i]:offsets[i+1]]
	}
	return out
}

func rowKey(seq int64) string {
	if seq >= 0 && seq < smallKeyLimit {
		return smallRowKeys[seq]
	}
	return "r:" + strconv.FormatInt(seq, 10)
}

func groupKey(seq int64) string {
	if seq >= 0 && seq < smallKeyLimit {
		return smallGroupKeys[seq]
	}
	return "g:" + strconv.FormatInt(seq, 10)
}

func turnSummaryKey(seq int64) string {
	if seq >= 0 && seq < smallKeyLimit {
		return smallTurnKeys[seq]
	}
	return "t:" + strconv.FormatInt(seq, 10)
}

func workKey(seq int64) string {
	if seq >= 0 && seq < smallKeyLimit {
		return smallWorkKeys[seq]
	}
	return "w:" + strconv.FormatInt(seq, 10)
}

func fileKey(seq int64) string {
	if seq >= 0 && seq < smallKeyLimit {
		return smallFileKeys[seq]
	}
	return "f:" + strconv.FormatInt(seq, 10)
}

func atKey(seq int64) string {
	if seq >= 0 && seq < smallKeyLimit {
		return smallAtKeys[seq]
	}
	return "at:" + strconv.FormatInt(seq, 10)
}

// rep is the row an entry stands for at turn boundaries: a group's latest call, as Paseo's group host takes the latest call's turn.
func (e *Entry) rep() *protocol.TimelineRow {
	switch e.Kind {
	case EntryToolGroup:
		return &e.Calls[len(e.Calls)-1]
	case EntryRow:
		return &e.Row
	}
	return nil
}

// groupToolCalls folds runs of consecutive groupable rows in one turn (Paseo grouping.ts prepareGroupedHistory). A run of one stays a plain row.
func groupToolCalls(rows []protocol.TimelineRow, pinned func(string) bool) []Entry {
	initCap := len(rows) / 4
	if initCap < 16 {
		initCap = len(rows)
	}
	return groupToolCallsInto(make([]Entry, 0, initCap), rows, pinned)
}

func groupToolCallsInto(out []Entry, rows []protocol.TimelineRow, pinned func(string) bool) []Entry {
	pendStart := -1
	pendEnd := -1
	flush := func() {
		switch pendEnd - pendStart {
		case 0:
		case 1:
			r := &rows[pendStart]
			out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: *r})
		default:
			calls := rows[pendStart:pendEnd:pendEnd]
			out = append(out, Entry{Kind: EntryToolGroup, Key: groupKey(calls[0].Sequence), Calls: calls, Summary: Summarize(calls)})
		}
		pendStart, pendEnd = -1, -1
	}
	for i := range rows {
		r := &rows[i]
		if isGroupablePtr(r) {
			if pendEnd > pendStart && isTurnBoundary(&rows[pendEnd-1], r) {
				flush()
			}
			if pendStart < 0 {
				if pinned != nil && pinned(rowKey(r.Sequence)) {
					out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: *r})
					continue
				}
				pendStart = i
				pendEnd = i + 1
			} else {
				pendEnd = i + 1
			}
			continue
		}
		flush()
		out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: *r})
	}
	flush()
	return out
}

func plainEntries(rows []protocol.TimelineRow) []Entry {
	out := make([]Entry, len(rows))
	for i := range rows {
		out[i] = Entry{Kind: EntryRow, Key: rowKey(rows[i].Sequence), Row: rows[i]}
	}
	return out
}

func isReply(e Entry) bool {
	return isReplyPtr(&e)
}

func isReplyPtr(e *Entry) bool {
	return e.Kind == EntryRow && e.Row.Item.Type == protocol.TimelineAssistantMessage
}

func isRowReply(r *protocol.TimelineRow) bool {
	return r.Item.Type == protocol.TimelineAssistantMessage
}

// staysVisibleWhenCollapsed keeps turn triggers, context markers, goal completion dividers, restack verifications, the note that a turn was cut short and published visuals out of a folded turn; a visual is part of the answer and shows above the reply.
func staysVisibleWhenCollapsed(e *Entry) bool {
	if e.Kind != EntryRow {
		return false
	}
	return rowStaysVisibleWhenCollapsed(&e.Row)
}

func rowStaysVisibleWhenCollapsed(r *protocol.TimelineRow) bool {
	switch r.Item.Type {
	case protocol.TimelineCompaction, protocol.TimelineProviderSwitch, protocol.TimelineVisual, protocol.TimelineGoalAchieved, protocol.TimelineRestack, protocol.TimelineTurnInterrupted:
		return true
	}
	return isTurnTriggerPtr(r)
}

// lastReplyIndex finds the start of the turn's last reply in [start, end), keeping a reply split across rows of one provider message whole.
func lastReplyIndex(entries []Entry, start, end int) int {
	for i := end - 1; i >= start; i-- {
		if !isReplyPtr(&entries[i]) {
			continue
		}
		id := entries[i].Row.Item.ProviderMessageID
		for i > start && id != "" && isReplyPtr(&entries[i-1]) && entries[i-1].Row.Item.ProviderMessageID == id {
			i--
		}
		return i
	}
	return -1
}

func lastRowReplyIndex(rows []protocol.TimelineRow, start, end int) int {
	for i := end - 1; i >= start; i-- {
		if !isRowReply(&rows[i]) {
			continue
		}
		id := rows[i].Item.ProviderMessageID
		for i > start && id != "" && isRowReply(&rows[i-1]) && rows[i-1].Item.ProviderMessageID == id {
			i--
		}
		return i
	}
	return -1
}

func appendFlattenedEntry(out []Entry, e *Entry, nested bool) []Entry {
	if e.Kind == EntryToolGroup {
		for i := range e.Calls {
			c := &e.Calls[i]
			out = append(out, Entry{Kind: EntryRow, Key: rowKey(c.Sequence), Row: *c, Nested: nested})
		}
		return out
	}
	cp := *e
	cp.Nested = nested
	return append(out, cp)
}

func summarizeEntries(entries []Entry) (Summary, bool) {
	var s Summary
	var edited, read smallStringSet
	hasReply := false
	for i := range entries {
		e := &entries[i]
		switch e.Kind {
		case EntryToolGroup:
			for j := range e.Calls {
				accumulateSummary(&e.Calls[j], &s, &edited, &read)
			}
		case EntryRow:
			if e.Row.Item.Type == protocol.TimelineAssistantMessage {
				hasReply = true
			} else if (e.Row.Item.Type == protocol.TimelineToolCall || e.Row.Item.Type == protocol.TimelineReasoning) && !isTurnTriggerPtr(&e.Row) {
				accumulateSummary(&e.Row, &s, &edited, &read)
			}
		}
	}
	s.EditedFiles = edited.len()
	s.ReadFiles = read.len()
	return s, hasReply
}

func summarizeRowsAndReply(rows []protocol.TimelineRow) (Summary, bool) {
	var s Summary
	var edited, read smallStringSet
	hasReply := false
	for i := range rows {
		r := &rows[i]
		if r.Item.Type == protocol.TimelineAssistantMessage {
			hasReply = true
			continue
		}
		accumulateSummary(r, &s, &edited, &read)
	}
	s.EditedFiles = edited.len()
	s.ReadFiles = read.len()
	return s, hasReply
}

// collapseTurnsInto folds each answered turn behind a summary row under its prompt.
func collapseTurnsInto(out []Entry, entries []Entry, latestTurnOpen bool, expanded func(hostSeq int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) []Entry {
	runStart := 0
	flushRun := func(runEnd int) {
		var host *Entry
		if runStart > 0 {
			host = &entries[runStart-1]
		}
		closed := runEnd < len(entries) || !latestTurnOpen
		reply := lastReplyIndex(entries, runStart, runEnd)
		if host == nil || host.Kind != EntryRow ||
			(host.Row.Item.Type != protocol.TimelineUserMessage && host.Row.Item.Type != protocol.TimelineToolCall) ||
			!closed || reply <= runStart || held != nil && held(host.Row.Sequence, entries[runEnd-1].rep().Sequence) {
			out = append(out, entries[runStart:runEnd]...)
			return
		}
		folded := entries[runStart:reply]
		sum, hasReply := summarizeEntries(folded)
		if !sum.HasWork() && !hasReply {
			out = append(out, entries[runStart:runEnd]...)
			return
		}
		hostSeq := host.Row.Sequence
		open := expanded != nil && expanded(hostSeq)
		out = append(out, Entry{Kind: EntryTurnSummary, Key: turnSummaryKey(hostSeq), HostSeq: hostSeq, Expanded: open, Summary: sum})
		if open {
			for i := range folded {
				if pinned != nil && pinned(folded[i].Key) {
					out = append(out, folded[i])
					continue
				}
				out = appendFlattenedEntry(out, &folded[i], true)
			}
		} else {
			for i := range folded {
				if staysVisibleWhenCollapsed(&folded[i]) {
					out = append(out, folded[i])
				}
			}
		}
		out = append(out, entries[reply:runEnd]...)
	}
	for i := range entries {
		var prev *protocol.TimelineRow
		if i > 0 {
			prev = entries[i-1].rep()
		}
		first := i == 0 && entries[i].Kind == EntryRow && isTurnTriggerPtr(&entries[i].Row)
		if !first && !isTurnBoundary(prev, entries[i].rep()) {
			continue
		}
		flushRun(i)
		out = append(out, entries[i])
		runStart = i + 1
	}
	flushRun(len(entries))
	return out
}

// projectCollapseTurns fuses grouping and turn-collapsing into one pass so folded turns never allocate intermediate tool-group entries.
func projectCollapseTurns(visible []protocol.TimelineRow, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) []Entry {
	if len(visible) == 0 {
		return []Entry{}
	}
	initCap := len(visible) / 4
	if initCap < 16 {
		initCap = len(visible)
	}
	return projectCollapseTurnsInto(make([]Entry, 0, initCap), visible, latestTurnOpen, expanded, pinned, held)
}

func projectCollapseTurnsInto(out []Entry, visible []protocol.TimelineRow, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) []Entry {
	var scratch []Entry

	for start := 0; start < len(visible); {
		end := start + 1
		for end < len(visible) && !isTurnBoundary(&visible[end-1], &visible[end]) {
			end++
		}
		hasHost := start > 0 || isTurnTriggerPtr(&visible[start])
		if !hasHost {
			out = groupToolCallsInto(out, visible[start:end], pinned)
			if latestTurnOpen && end == len(visible) && len(out) > 0 && out[len(out)-1].Kind == EntryToolGroup {
				out[len(out)-1].Live = true
			}
			start = end
			continue
		}
		host := &visible[start]
		if isGroupablePtr(host) {
			// Rare case: a new TurnID starts directly on a groupable tool call or reasoning row.
			scratch = groupToolCallsInto(scratch[:0], visible[start:end], pinned)
			if latestTurnOpen && end == len(visible) && len(scratch) > 0 && scratch[len(scratch)-1].Kind == EntryToolGroup {
				scratch[len(scratch)-1].Live = true
			}
			out = collapseTurnsInto(out, scratch, latestTurnOpen && end == len(visible), expanded, pinned, held)
			start = end
			continue
		}
		out = append(out, Entry{Kind: EntryRow, Key: rowKey(host.Sequence), Row: *host})
		bodyStart := start + 1
		if bodyStart >= end {
			start = end
			continue
		}
		closed := end < len(visible) || !latestTurnOpen
		hostCanFold := host.Item.Type == protocol.TimelineUserMessage || host.Item.Type == protocol.TimelineToolCall
		reply := -1
		if hostCanFold && closed {
			reply = lastRowReplyIndex(visible, bodyStart, end)
		}
		if !hostCanFold || !closed || reply <= bodyStart || (held != nil && held(host.Sequence, visible[end-1].Sequence)) {
			out = groupToolCallsInto(out, visible[bodyStart:end], pinned)
			if latestTurnOpen && end == len(visible) && len(out) > 0 && out[len(out)-1].Kind == EntryToolGroup {
				out[len(out)-1].Live = true
			}
			start = end
			continue
		}
		foldedRows := visible[bodyStart:reply]
		sum, hasReply := summarizeRowsAndReply(foldedRows)
		if !sum.HasWork() && !hasReply {
			out = groupToolCallsInto(out, visible[bodyStart:end], pinned)
			start = end
			continue
		}
		hostSeq := host.Sequence
		open := expanded != nil && expanded(hostSeq)
		out = append(out, Entry{Kind: EntryTurnSummary, Key: turnSummaryKey(hostSeq), HostSeq: hostSeq, Expanded: open, Summary: sum})
		if open {
			if pinned == nil {
				for i := range foldedRows {
					r := &foldedRows[i]
					out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: *r, Nested: true})
				}
			} else {
				scratch = groupToolCallsInto(scratch[:0], foldedRows, pinned)
				for i := range scratch {
					if pinned(scratch[i].Key) {
						out = append(out, scratch[i])
						continue
					}
					out = appendFlattenedEntry(out, &scratch[i], true)
				}
			}
		} else {
			for i := range foldedRows {
				r := &foldedRows[i]
				if rowStaysVisibleWhenCollapsed(r) {
					out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: *r})
				}
			}
		}
		out = groupToolCallsInto(out, visible[reply:end], pinned)
		start = end
	}
	return out
}

// Project turns a session's timeline into the rows the chat shows under display. latestTurnOpen says the session is still working on its latest turn, which stays unfolded; expanded reports the turns the reader opened, by their prompt's sequence.
func Project(rows []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(hostSeq int64) bool) []Entry {
	return ProjectReading(rows, display, latestTurnOpen, expanded, nil, nil)
}

// ProjectReading preserves the identity of a reader's open log while the enclosing turn completes. held reports the finished turns that stay as they were while they ran, by the sequences of their prompt and of their last row.
func ProjectReading(rows []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) []Entry {
	if out, ok := projectReadingCached(rows, display, latestTurnOpen, expanded, pinned, held); ok {
		return out
	}
	out := project(rows, display, latestTurnOpen, expanded, pinned, held)
	markReplies(out)
	return out
}

func filterVisible(rows []protocol.TimelineRow) []protocol.TimelineRow {
	for i := range rows {
		if hiddenByApprovalPtr(&rows[i]) {
			visible := make([]protocol.TimelineRow, i, len(rows)-1)
			copy(visible, rows[:i])
			for j := i + 1; j < len(rows); j++ {
				if !hiddenByApprovalPtr(&rows[j]) {
					visible = append(visible, rows[j])
				}
			}
			return visible
		}
	}
	return rows
}

func project(rows []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) []Entry {
	visible := filterVisible(rows)
	if display == DisplayFull {
		return plainEntries(visible)
	}
	if display == DisplayCollapseTurns {
		return projectCollapseTurns(visible, latestTurnOpen, expanded, pinned, held)
	}
	entries := groupToolCalls(visible, pinned)
	if last := len(entries) - 1; latestTurnOpen && last >= 0 && entries[last].Kind == EntryToolGroup {
		entries[last].Live = true
	}
	return entries
}

// LastSequence is the sequence of the last row entries show, 0 without one.
func LastSequence(entries []Entry) int64 {
	if len(entries) == 0 {
		return 0
	}
	return entries[len(entries)-1].rep().Sequence
}

func entryFirstSeq(e *Entry) int64 {
	switch e.Kind {
	case EntryToolGroup:
		return e.Calls[0].Sequence
	case EntryRow:
		return e.Row.Sequence
	default:
		// The rows a turn summary stands for follow its prompt.
		return e.HostSeq + 1
	}
}

// UnreadEntry is the key of the entry that opens the unread part of a conversation, "" without one: the first entry with only rows after read, the last row the user has read, and with one no later than opened, the last row as the conversation was opened. A summary that also stands for read rows is not unread, nor is a message of the user's own.
func UnreadEntry(entries []Entry, read, opened int64) string {
	n := len(entries)
	if n == 0 || read >= opened || entryFirstSeq(&entries[n-1]) <= read {
		return ""
	}
	// Projected entries have monotonically non-decreasing first sequences; binary search to the first entry after read.
	lo, hi := 0, n
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if entryFirstSeq(&entries[mid]) <= read {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	for i := lo; i < n; i++ {
		e := &entries[i]
		if entryFirstSeq(e) > opened {
			return ""
		}
		if !(e.Kind == EntryRow && e.Row.Item.Type == protocol.TimelineUserMessage) {
			return e.Key
		}
	}
	return ""
}

// markReplies sets FirstReply and LastReply. The summary row a folded turn leaves has no row of its own and belongs to the turn it follows.
func markReplies(entries []Entry) {
	var prev *protocol.TimelineRow
	last := -1
	end := func() {
		if last >= 0 {
			entries[last].LastReply = true
		}
		last = -1
	}
	for i := range entries {
		row := entries[i].rep()
		if row == nil {
			continue
		}
		if isTurnBoundary(prev, row) {
			end()
		}
		prev = row
		if isReplyPtr(&entries[i]) {
			entries[i].FirstReply = last < 0
			last = i
		}
	}
	end()
}

func hasNonSpace(s string) bool {
	if s == "" {
		return false
	}
	if b := s[0]; b > ' ' && b < 0x80 {
		return true
	}
	return strings.TrimSpace(s) != ""
}

// Prompts returns the user messages of a timeline, oldest first, for the outline rail.
func Prompts(rows []protocol.TimelineRow) []protocol.TimelineRow {
	var out []protocol.TimelineRow
	for i := range rows {
		r := &rows[i]
		if r.Item.Type == protocol.TimelineUserMessage && hasNonSpace(r.Item.Text) {
			out = append(out, *r)
		}
	}
	return out
}

// ClosingReply is the reply that closes the latest turn, false while that has none or when the turn ended without one, such as with an error.
func ClosingReply(rows []protocol.TimelineRow) (protocol.TimelineRow, bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		r := &rows[i]
		if isTurnTriggerPtr(r) {
			break
		}
		if isRowReply(r) && r.Item.Limit == nil && !r.Item.Streaming && hasNonSpace(r.Item.Text) {
			return *r, true
		}
	}
	return protocol.TimelineRow{}, false
}

// CurrentStep reports only a live operation in the latest turn, never an earlier turn's last command.
func CurrentStep(rows []protocol.TimelineRow) string {
	for i := len(rows) - 1; i >= 0; i-- {
		r := &rows[i]
		if isTurnTriggerPtr(r) {
			break
		}
		if isRunningPtr(r) && r.Item.Type == protocol.TimelineToolCall {
			return stepNamePtr(r)
		}
	}
	return ""
}

// LatestStep is the operation of calls that runs now or, between two, the one that ran last.
func LatestStep(calls []protocol.TimelineRow) string {
	if s := CurrentStep(calls); s != "" {
		return s
	}
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Item.Type == protocol.TimelineToolCall {
			return stepNamePtr(&calls[i])
		}
	}
	return ""
}

func stepNamePtr(r *protocol.TimelineRow) string {
	if d := r.Item.Detail; d != nil {
		candidates := [5]string{d.Command, d.FilePath, d.Query, d.Description, d.URL}
		for _, s := range candidates {
			if s == "" {
				continue
			}
			if v := strings.TrimSpace(s); v != "" {
				first, _, _ := strings.Cut(v, "\n")
				return r.Item.ToolName + " · " + first
			}
		}
	}
	return r.Item.ToolName
}
