package chatview

import (
	"slices"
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
	return slices.ContainsFunc(s.Rows, func(r protocol.TimelineRow) bool { return CallFailed(r.Item) })
}

// Steps groups what the session did into steps. Of the task lists only the latest is one, at the place of the first.
func Steps(rows []protocol.TimelineRow) []Step {
	reads := func(r protocol.TimelineRow) bool {
		return r.Item.Type == protocol.TimelineToolCall && r.Item.Detail != nil && r.Item.Detail.Type == protocol.ToolDetailRead && r.Item.ToolStatus != protocol.ToolCallFailed
	}
	var out []Step
	todo := -1
	for _, r := range rows {
		n := len(out)
		switch {
		case r.Item.Type == protocol.TimelineTodo && todo >= 0:
			out[todo].Rows = []protocol.TimelineRow{r}
			continue
		case r.Item.Type == protocol.TimelineTodo:
			todo = n
		case n > 0 && reads(r) && reads(out[n-1].Row()):
			out[n-1].Rows = append(out[n-1].Rows, r)
			continue
		}
		out = append(out, Step{Key: rowKey(r.Sequence), Rows: []protocol.TimelineRow{r}})
	}
	return out
}

// CurrentCall is the tool call that runs now, false between calls.
func CurrentCall(rows []protocol.TimelineRow) (protocol.TimelineRow, bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		if r := rows[i]; r.Item.Type == protocol.TimelineToolCall && isRunning(r) {
			return r, true
		}
	}
	return protocol.TimelineRow{}, false
}

// LineDelta counts the lines an edit added and removed, without the unchanged ones around the change.
func LineDelta(before, after string) (added, removed int) {
	a, b := lines(before), lines(after)
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return len(b), len(a)
}

func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
