package chatview

import (
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// timeGap is the silence after which the phone's conversation says when it went on.
const timeGap = 30 * time.Minute

// PhoneKind is what a PhoneEntry shows.
type PhoneKind uint8

const (
	// PhoneRow is a timeline row that stands on its own: the user's message, a reply, an error or a card.
	PhoneRow PhoneKind = iota
	// PhoneWork is everything the session did in one turn, in one row.
	PhoneWork
	// PhoneFiles is what a finished turn changed.
	PhoneFiles
	// PhoneTime says when the conversation went on after a pause.
	PhoneTime
)

// PhoneEntry is one line of the phone's conversation.
type PhoneEntry struct {
	// Key is stable while a turn runs and once it is done.
	Key string
	// Row is the row of a PhoneRow, and for PhoneFiles the one that carries the turn's diff.
	Row protocol.TimelineRow
	// Turn is the sequence of the row the turn of a PhoneWork starts with, and Steps what the session did in it, oldest first: its tool calls, thoughts and task lists, and once the turn is folded what it said before its answer.
	Turn  int64
	Steps []protocol.TimelineRow
	// Elapsed is how long a finished turn took.
	Elapsed time.Duration
	At      time.Time
	Kind    PhoneKind
	// Live marks the work the session is doing now.
	Live bool
}

// PhoneTurns lays rows out for the phone's conversation. open says the session is still on its latest turn, and working that it does not wait for the user. A finished turn folds into one row of work and its last reply, except the ones unfolded names, which the user may be reading.
func PhoneTurns(rows []protocol.TimelineRow, open, working bool, unfolded func(turn int64) bool) []PhoneEntry {
	if out, ok := phoneTurnsCached(rows, open, working, unfolded); ok {
		return out
	}
	visible := filterVisible(rows)
	if len(visible) == 0 {
		return nil
	}
	initCap := len(visible) / 3
	if initCap < 8 {
		initCap = len(visible)
	}
	out := make([]PhoneEntry, 0, initCap)
	var restScratch []PhoneEntry
	var last time.Time
	for start := 0; start < len(visible); {
		end := start + 1
		for end < len(visible) && !isTurnTriggerPtr(&visible[end]) && continuesTurnPtr(&visible[end-1], &visible[end]) {
			end++
		}
		turn := visible[start:end]
		if first := &turn[0]; !first.Timestamp.IsZero() && first.Timestamp.Sub(last) >= timeGap {
			out = append(out, PhoneEntry{Kind: PhoneTime, Key: atKey(first.Sequence), At: first.Timestamp})
		}
		latest := end == len(visible)
		out, restScratch = appendPhoneTurn(out, restScratch[:0], turn, latest && open, latest && working, unfolded)
		last = turn[len(turn)-1].Timestamp
		start = end
	}
	return out
}

func appendPhoneTurn(out, rest []PhoneEntry, turn []protocol.TimelineRow, open, working bool, unfolded func(int64) bool) ([]PhoneEntry, []PhoneEntry) {
	id := turn[0].Sequence
	work := PhoneEntry{Kind: PhoneWork, Key: workKey(id), Turn: id, Live: working, Elapsed: turn[len(turn)-1].Timestamp.Sub(turn[0].Timestamp)}
	if isTurnTriggerPtr(&turn[0]) {
		out = append(out, PhoneEntry{Kind: PhoneRow, Key: rowKey(turn[0].Sequence), Row: turn[0]})
	}
	fold := !open && (unfolded == nil || !unfolded(id))
	answer := lastReply(turn)
	var files *protocol.TimelineRow
	// Fast path: check if all steps form a single contiguous subslice of turn (the common case) to avoid allocating and copying work.Steps.
	stepStart, stepEnd := -1, -1
	contiguous := true
	for i := range turn {
		r := &turn[i]
		if r.Item.TurnDurationMs > 0 {
			work.Elapsed = time.Duration(r.Item.TurnDurationMs) * time.Millisecond
		}
		if d := r.Item.TurnDiff; d != nil && d.Files > 0 {
			files = r
		}
		switch {
		case i == 0 && isTurnTriggerPtr(r):
		case isStepPtr(r), fold && r.Item.Type == protocol.TimelineAssistantMessage && i < answer:
			if contiguous {
				if stepStart < 0 {
					stepStart, stepEnd = i, i+1
				} else if stepEnd == i {
					stepEnd = i + 1
				} else {
					contiguous = false
					work.Steps = make([]protocol.TimelineRow, 0, len(turn)-1)
					work.Steps = append(work.Steps, turn[stepStart:stepEnd]...)
					work.Steps = append(work.Steps, *r)
				}
			} else {
				work.Steps = append(work.Steps, *r)
			}
		default:
			rest = append(rest, PhoneEntry{Kind: PhoneRow, Key: rowKey(r.Sequence), Row: *r})
		}
	}
	if contiguous && stepStart >= 0 {
		work.Steps = turn[stepStart:stepEnd:stepEnd]
	}
	shown := len(work.Steps) > 0 || working
	if shown && fold {
		out = append(out, work)
	}
	out = append(out, rest...)
	if shown && !fold {
		out = append(out, work)
	}
	if files != nil && !open {
		out = append(out, PhoneEntry{Kind: PhoneFiles, Key: fileKey(id), Row: *files})
	}
	return out, rest
}

// isStep reports whether r is part of what the session did rather than something it says to the user.
func isStep(r protocol.TimelineRow) bool {
	return isStepPtr(&r)
}

func isStepPtr(r *protocol.TimelineRow) bool {
	switch r.Item.Type {
	case protocol.TimelineReasoning, protocol.TimelineTodo:
		return true
	case protocol.TimelineToolCall:
		// That Kaji stopped reporting failed checks waits for the user, who does not open the work of a finished turn to find it.
		return !isTurnTriggerPtr(r) && r.Item.ToolName != "checks_given_up"
	}
	return false
}

// lastReply is where the turn's last reply starts, which one provider message may spread over several rows, -1 without one.
func lastReply(turn []protocol.TimelineRow) int {
	for i := len(turn) - 1; i >= 0; i-- {
		if turn[i].Item.Type != protocol.TimelineAssistantMessage {
			continue
		}
		id := turn[i].Item.ProviderMessageID
		for i > 0 && id != "" && turn[i-1].Item.Type == protocol.TimelineAssistantMessage && turn[i-1].Item.ProviderMessageID == id {
			i--
		}
		return i
	}
	return -1
}

// Step is one row of the phone's list of steps: a tool call, a thought, a task list or something the session said on the way. Files read one after another are one step.
type Step struct {
	Key  string
	Rows []protocol.TimelineRow
}

// Row is the row the step shows.
func (s Step) Row() protocol.TimelineRow { return s.Rows[len(s.Rows)-1] }

// Failed reports a tool call that did not work.
func (s Step) Failed() bool {
	for i := range s.Rows {
		if callFailed(&s.Rows[i].Item) {
			return true
		}
	}
	return false
}

func isReadStepPtr(r *protocol.TimelineRow) bool {
	return r.Item.Type == protocol.TimelineToolCall && r.Item.Detail != nil && r.Item.Detail.Type == protocol.ToolDetailRead && r.Item.ToolStatus != protocol.ToolCallFailed
}

// Steps groups what the session did into steps. Of the task lists only the latest is one, at the place of the first.
func Steps(rows []protocol.TimelineRow) []Step {
	if len(rows) == 0 {
		return nil
	}
	out := make([]Step, 0, len(rows))
	todo := -1
	// Track contiguous subslice bounds of the tail Step when it is a read run directly aliasing rows.
	lastReadStart, lastReadEnd := -1, -1
	for i := range rows {
		r := &rows[i]
		n := len(out)
		switch {
		case r.Item.Type == protocol.TimelineTodo && todo >= 0:
			out[todo].Rows = rows[i : i+1 : i+1]
			continue
		case r.Item.Type == protocol.TimelineTodo:
			todo = n
			lastReadStart, lastReadEnd = -1, -1
		case n > 0 && isReadStepPtr(r) && isReadStepPtr(&out[n-1].Rows[len(out[n-1].Rows)-1]):
			if lastReadStart >= 0 && lastReadEnd == i {
				lastReadEnd = i + 1
				out[n-1].Rows = rows[lastReadStart:lastReadEnd:lastReadEnd]
			} else {
				if lastReadStart >= 0 {
					// Discontiguous read after an intervening todo update: materialize owned slice once.
					cp := make([]protocol.TimelineRow, len(out[n-1].Rows), len(out[n-1].Rows)+2)
					copy(cp, out[n-1].Rows)
					out[n-1].Rows = cp
					lastReadStart, lastReadEnd = -1, -1
				}
				out[n-1].Rows = append(out[n-1].Rows, *r)
			}
			continue
		default:
			if isReadStepPtr(r) {
				lastReadStart, lastReadEnd = i, i+1
			} else {
				lastReadStart, lastReadEnd = -1, -1
			}
		}
		out = append(out, Step{Key: rowKey(r.Sequence), Rows: rows[i : i+1 : i+1]})
	}
	return out
}

// CurrentCall is the tool call that runs now, false between calls.
func CurrentCall(rows []protocol.TimelineRow) (protocol.TimelineRow, bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		r := &rows[i]
		if r.Item.Type == protocol.TimelineToolCall && isRunningPtr(r) {
			return *r, true
		}
	}
	return protocol.TimelineRow{}, false
}

// LineDelta counts the lines an edit added and removed, without the unchanged ones around the change.
func LineDelta(before, after string) (added, removed int) {
	if before == "" {
		if after == "" {
			return 0, 0
		}
		return 1 + strings.Count(strings.TrimSuffix(after, "\n"), "\n"), 0
	}
	if after == "" {
		return 0, 1 + strings.Count(strings.TrimSuffix(before, "\n"), "\n")
	}
	a := strings.TrimSuffix(before, "\n")
	b := strings.TrimSuffix(after, "\n")
	if a == b {
		return 0, 0
	}
	// Strip matching leading lines without allocating.
	for {
		ia := strings.IndexByte(a, '\n')
		ib := strings.IndexByte(b, '\n')
		lineA := a
		if ia >= 0 {
			lineA = a[:ia]
		}
		lineB := b
		if ib >= 0 {
			lineB = b[:ib]
		}
		if lineA != lineB {
			break
		}
		if ia < 0 && ib < 0 {
			return 0, 0
		}
		if ia < 0 {
			return 1 + strings.Count(b[ib+1:], "\n"), 0
		}
		if ib < 0 {
			return 0, 1 + strings.Count(a[ia+1:], "\n")
		}
		a = a[ia+1:]
		b = b[ib+1:]
	}
	// Strip matching trailing lines without allocating.
	for {
		ia := strings.LastIndexByte(a, '\n')
		ib := strings.LastIndexByte(b, '\n')
		if a[ia+1:] != b[ib+1:] {
			break
		}
		if ia < 0 && ib < 0 {
			return 0, 0
		}
		if ia < 0 {
			return 1 + strings.Count(b[:ib], "\n"), 0
		}
		if ib < 0 {
			return 0, 1 + strings.Count(a[:ia], "\n")
		}
		a = a[:ia]
		b = b[:ib]
	}
	return 1 + strings.Count(b, "\n"), 1 + strings.Count(a, "\n")
}
