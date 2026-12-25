// Package chatview holds the presentation logic of the agent chat that does not depend on the UI toolkit: folding tool calls and finished turns into summary rows, and walking the prompts already sent from an empty composer.
package chatview

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Display says how much of an agent's work the chat shows, as Paseo's chatDisplay setting.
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

// Summary counts what a stretch of agent work did, as Paseo's OverviewSummary.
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
	Kind EntryKind
	// Key is stable for the same row across projections: "r:<seq>" for a row, "g:<first seq>" for a group, "t:<host seq>" for a turn summary.
	Key string
	// Row is the row an EntryRow shows.
	Row protocol.TimelineRow
	// Calls are the rows an EntryToolGroup stands for, oldest first.
	Calls []protocol.TimelineRow
	// HostSeq is the sequence of the prompt a turn summary folds the work of.
	HostSeq int64
	// Expanded reports whether a turn summary shows its rows beneath it.
	Expanded bool
	// Nested marks a row shown inside an expanded turn.
	Nested bool
	// Summary counts the work of a group or a folded turn.
	Summary Summary
	// Live marks the group the agent works on now: the last entry of a turn that still runs, between two calls as well.
	Live bool
	// FirstReply and LastReply mark the replies that open and close what a turn shows of them: the first carries the speaker, the last the actions.
	FirstReply, LastReply bool
}

// deliveredPromptTools are the tool calls the daemon projects from prompts it delivered, which start a turn as a user message does (Paseo protocol/timeline-turn.ts).
var deliveredPromptTools = map[string]bool{
	"heartbeat":              true,
	"agent_message":          true,
	"agent_finished":         true,
	"agent_errored":          true,
	"agent_needs_permission": true,
	"agent_closed":           true,
	"agent_question":         true,
	"agent_reply":            true,
	"plugin_continue":        true,
	"lock_granted":           true,
	"lock_lost":              true,
}

// IsTurnTrigger reports whether the row starts a turn when history has no turn IDs.
func IsTurnTrigger(r protocol.TimelineRow) bool {
	switch r.Item.Type {
	case protocol.TimelineUserMessage, protocol.TimelineProviderSwitch, protocol.TimelineUsageResumed, protocol.TimelineGoalTurn:
		return true
	case protocol.TimelineToolCall:
		return deliveredPromptTools[r.Item.ToolName]
	}
	return false
}

// continuesTurn follows Paseo's continuesTimelineTurn: canonical turn IDs win, else each trigger starts a turn.
func continuesTurn(prev, next protocol.TimelineRow) bool {
	if prev.Item.TurnID != "" && next.Item.TurnID != "" {
		return prev.Item.TurnID == next.Item.TurnID
	}
	return !IsTurnTrigger(next)
}

func isTurnBoundary(prev, next *protocol.TimelineRow) bool {
	return prev != nil && next != nil && !continuesTurn(*prev, *next)
}

// hiddenByApproval reports a plan tool row the plan approval card presents instead (Paseo detail-level/projection.ts visibleToolCallItems).
func hiddenByApproval(r protocol.TimelineRow) bool {
	if r.Item.Type != protocol.TimelineToolCall {
		return false
	}
	return r.Item.ToolName == "ExitPlanMode" || (r.Item.ToolName == "plan_approval" && r.Item.ToolStatus == protocol.ToolCallRunning)
}

func isGroupable(r protocol.TimelineRow) bool {
	switch r.Item.Type {
	case protocol.TimelineReasoning:
		return true
	case protocol.TimelineToolCall:
		if IsTurnTrigger(r) {
			return false
		}
		if r.Item.Detail != nil && r.Item.Detail.Type == protocol.ToolDetailPlan {
			return false
		}
		return strings.ToLower(strings.TrimSpace(r.Item.ToolName)) != "speak"
	}
	return false
}

func isRunning(r protocol.TimelineRow) bool {
	if r.Item.Type == protocol.TimelineReasoning {
		return r.Item.Streaming
	}
	return r.Item.ToolStatus == protocol.ToolCallRunning || r.Item.ToolStatus == protocol.ToolCallWaiting
}

// CallFailed reports a tool call that did not work, by its status or by the exit code of a command its provider reports as completed.
func CallFailed(it protocol.TimelineItem) bool {
	switch it.ToolStatus {
	case protocol.ToolCallFailed:
		return true
	case protocol.ToolCallCompleted:
		return it.Detail != nil && it.Detail.ExitCode != nil && *it.Detail.ExitCode != 0
	}
	return false
}

var directSearchTool = regexp.MustCompile(`(?:^|[_.:/])(?:web_search|llm_context)$`)

// Summarize counts tool calls by what they did, for any summary of a stretch of agent work.
func Summarize(calls []protocol.TimelineRow) Summary {
	var s Summary
	edited := map[string]bool{}
	read := map[string]bool{}
	for _, c := range calls {
		if c.Item.Type == protocol.TimelineReasoning {
			s.Thoughts++
			continue
		}
		if c.Item.Type != protocol.TimelineToolCall || IsTurnTrigger(c) {
			continue
		}
		if CallFailed(c.Item) {
			s.Failed++
		}
		name := strings.ToLower(strings.TrimSpace(c.Item.ToolName))
		var kind protocol.ToolCallDetailType
		path := ""
		if c.Item.Detail != nil {
			kind = c.Item.Detail.Type
			path = c.Item.Detail.FilePath
		}
		switch {
		case kind == protocol.ToolDetailEdit || kind == protocol.ToolDetailWrite:
			edited[path] = true
		case kind == protocol.ToolDetailShell:
			s.Commands++
		case kind == protocol.ToolDetailRead:
			read[path] = true
		case kind == protocol.ToolDetailSearch || directSearchTool.MatchString(name):
			s.Searches++
		default:
			s.OtherTools++
		}
	}
	s.EditedFiles = len(edited)
	s.ReadFiles = len(read)
	return s
}

func rowKey(seq int64) string { return "r:" + strconv.FormatInt(seq, 10) }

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
	out := make([]Entry, 0, len(rows))
	var pending []protocol.TimelineRow
	flush := func() {
		switch len(pending) {
		case 0:
		case 1:
			out = append(out, Entry{Kind: EntryRow, Key: rowKey(pending[0].Sequence), Row: pending[0]})
		default:
			calls := append([]protocol.TimelineRow(nil), pending...)
			out = append(out, Entry{Kind: EntryToolGroup, Key: "g:" + strconv.FormatInt(calls[0].Sequence, 10), Calls: calls, Summary: Summarize(calls)})
		}
		pending = pending[:0]
	}
	for _, r := range rows {
		if isGroupable(r) {
			if len(pending) > 0 && isTurnBoundary(&pending[len(pending)-1], &r) {
				flush()
			}
			if len(pending) == 0 && pinned != nil && pinned(rowKey(r.Sequence)) {
				out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: r})
				continue
			}
			pending = append(pending, r)
			continue
		}
		flush()
		out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: r})
	}
	flush()
	return out
}

func plainEntries(rows []protocol.TimelineRow) []Entry {
	out := make([]Entry, 0, len(rows))
	for _, r := range rows {
		out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: r})
	}
	return out
}

func isReply(e Entry) bool {
	return e.Kind == EntryRow && e.Row.Item.Type == protocol.TimelineAssistantMessage
}

// staysVisibleWhenCollapsed keeps turn triggers, context markers, goal completion dividers, restack verifications and published visuals out of a folded turn; a visual is part of the answer and shows above the reply.
func staysVisibleWhenCollapsed(e Entry) bool {
	if e.Kind != EntryRow {
		return false
	}
	switch e.Row.Item.Type {
	case protocol.TimelineCompaction, protocol.TimelineProviderSwitch, protocol.TimelineVisual, protocol.TimelineGoalAchieved, protocol.TimelineRestack:
		return true
	}
	return IsTurnTrigger(e.Row)
}

// lastReplyIndex finds the start of the turn's last reply in [start, end), keeping a reply split across rows of one provider message whole.
func lastReplyIndex(entries []Entry, start, end int) int {
	for i := end - 1; i >= start; i-- {
		if !isReply(entries[i]) {
			continue
		}
		id := entries[i].Row.Item.ProviderMessageID
		for i > start && id != "" && isReply(entries[i-1]) && entries[i-1].Row.Item.ProviderMessageID == id {
			i--
		}
		return i
	}
	return -1
}

func flatten(entries []Entry, nested bool) []Entry {
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if e.Kind == EntryToolGroup {
			for _, c := range e.Calls {
				out = append(out, Entry{Kind: EntryRow, Key: rowKey(c.Sequence), Row: c, Nested: nested})
			}
			continue
		}
		e.Nested = nested
		out = append(out, e)
	}
	return out
}

func callsOf(entries []Entry) []protocol.TimelineRow {
	var calls []protocol.TimelineRow
	for _, e := range entries {
		switch e.Kind {
		case EntryToolGroup:
			calls = append(calls, e.Calls...)
		case EntryRow:
			if (e.Row.Item.Type == protocol.TimelineToolCall || e.Row.Item.Type == protocol.TimelineReasoning) && !IsTurnTrigger(e.Row) {
				calls = append(calls, e.Row)
			}
		}
	}
	return calls
}

// collapseTurns folds each answered turn behind a summary row under its prompt (Paseo turn-collapse/model.ts): everything the agent did before its last reply collapses into that row, and the last reply stays. A turn folds only once it is complete, held does not name it, and it called tools or replied before its last reply.
func collapseTurns(entries []Entry, latestTurnOpen bool, expanded func(hostSeq int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) []Entry {
	out := make([]Entry, 0, len(entries))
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
		sum := Summarize(callsOf(folded))
		hasReply := false
		for _, e := range folded {
			if isReply(e) {
				hasReply = true
				break
			}
		}
		if !sum.HasWork() && !hasReply {
			out = append(out, entries[runStart:runEnd]...)
			return
		}
		hostSeq := host.Row.Sequence
		open := expanded != nil && expanded(hostSeq)
		out = append(out, Entry{Kind: EntryTurnSummary, Key: "t:" + strconv.FormatInt(hostSeq, 10), HostSeq: hostSeq, Expanded: open, Summary: sum})
		if open {
			for _, entry := range folded {
				if pinned != nil && pinned(entry.Key) {
					out = append(out, entry)
					continue
				}
				out = append(out, flatten([]Entry{entry}, true)...)
			}
		} else {
			for _, e := range folded {
				if staysVisibleWhenCollapsed(e) {
					out = append(out, e)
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
		first := i == 0 && entries[i].Kind == EntryRow && IsTurnTrigger(entries[i].Row)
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

// Project turns an agent's timeline into the rows the chat shows under display. latestTurnOpen says the agent is still working on its latest turn, which stays unfolded; expanded reports the turns the reader opened, by their prompt's sequence.
func Project(rows []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(hostSeq int64) bool) []Entry {
	return ProjectReading(rows, display, latestTurnOpen, expanded, nil, nil)
}

// ProjectReading preserves the identity of a reader's open log while the enclosing turn completes. held reports the finished turns that stay as they were while they ran, by the sequences of their prompt and of their last row.
func ProjectReading(rows []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) []Entry {
	out := project(rows, display, latestTurnOpen, expanded, pinned, held)
	markReplies(out)
	return out
}

func project(rows []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) []Entry {
	visible := make([]protocol.TimelineRow, 0, len(rows))
	for _, r := range rows {
		if !hiddenByApproval(r) {
			visible = append(visible, r)
		}
	}
	if display == DisplayFull {
		return plainEntries(visible)
	}
	entries := groupToolCalls(visible, pinned)
	if last := len(entries) - 1; latestTurnOpen && last >= 0 && entries[last].Kind == EntryToolGroup {
		entries[last].Live = true
	}
	if display != DisplayCollapseTurns {
		return entries
	}
	return collapseTurns(entries, latestTurnOpen, expanded, pinned, held)
}

// LastSequence is the sequence of the last row entries show, 0 without one.
func LastSequence(entries []Entry) int64 {
	if len(entries) == 0 {
		return 0
	}
	return entries[len(entries)-1].rep().Sequence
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
		if isReply(entries[i]) {
			entries[i].FirstReply = last < 0
			last = i
		}
	}
	end()
}

// Prompts returns the user messages of a timeline, oldest first, for the outline rail.
func Prompts(rows []protocol.TimelineRow) []protocol.TimelineRow {
	var out []protocol.TimelineRow
	for _, r := range rows {
		if r.Item.Type == protocol.TimelineUserMessage && strings.TrimSpace(r.Item.Text) != "" {
			out = append(out, r)
		}
	}
	return out
}

// CurrentStep reports only a live operation in the latest turn, never an earlier turn's last command.
func CurrentStep(rows []protocol.TimelineRow) string {
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if IsTurnTrigger(r) {
			break
		}
		if isRunning(r) && r.Item.Type == protocol.TimelineToolCall {
			return stepName(r)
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
			return stepName(calls[i])
		}
	}
	return ""
}

func stepName(r protocol.TimelineRow) string {
	if d := r.Item.Detail; d != nil {
		for _, s := range []string{d.Command, d.FilePath, d.Query, d.Description, d.URL} {
			if v := strings.TrimSpace(s); v != "" {
				first, _, _ := strings.Cut(v, "\n")
				return r.Item.ToolName + " · " + first
			}
		}
	}
	return r.Item.ToolName
}
