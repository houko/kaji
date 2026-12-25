//go:build !js

package agent

import (
	"path"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// AgentSnapshot.Doing follows the tool calls of the running turn. It lives in memory and is pushed without saving the agent: a new UpdatedAt would reorder every list that sorts by it.
const (
	// doingPushDelay gathers changes, so an agent pushes at most one a second and a command that is over at once is not shown.
	doingPushDelay = time.Second
	// doingLinger keeps an edit or a read shown after it ended. Those calls take milliseconds; writing the next one is what takes the time.
	doingLinger = 10 * time.Second
)

// doingPace holds the durations above; zero means the default, and tests shrink them.
type doingPace struct{ delay, linger time.Duration }

// toolDoing is what one tool call does.
type toolDoing struct {
	callID string
	doing  protocol.AgentDoing
	// command is the shell command doing was read from.
	command string
}

// turnDoing follows the tool calls of one turn. Its sink's mu guards it.
type turnDoing struct {
	// running are the calls that have not ended, oldest first.
	running []toolDoing
	// last is the call that ended last, at endedAt.
	last    toolDoing
	endedAt time.Time
	timer   *time.Timer
}

func (t *turnDoing) stop() {
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

// note takes in the state of a tool call.
func (t *turnDoing) note(row *protocol.TimelineRow, now time.Time) {
	i := slices.IndexFunc(t.running, func(d toolDoing) bool { return d.callID == row.Item.CallID })
	command := ""
	if row.Item.Detail != nil {
		command = row.Item.Detail.Command
	}
	switch row.Item.ToolStatus {
	case protocol.ToolCallRunning, protocol.ToolCallWaiting:
		if i < 0 {
			t.running = append(t.running, toolDoing{callID: row.Item.CallID, doing: protocol.AgentDoing{Since: row.Timestamp}})
			i = len(t.running) - 1
		} else if command != "" && t.running[i].command == command {
			// Only its output grew.
			return
		}
		d := &t.running[i]
		d.command = command
		d.doing.Kind, d.doing.Detail = doingOfTool(row.Item)
	default:
		if i < 0 {
			return
		}
		t.last, t.endedAt = t.running[i], now
		t.running = slices.Delete(t.running, i, i+1)
	}
}

// at is what the turn does at now, and after how long that changes by itself, 0 for never. Between tools the zero Since stands for the start of the turn.
func (t *turnDoing) at(now time.Time, linger time.Duration) (protocol.AgentDoing, time.Duration) {
	if n := len(t.running); n > 0 {
		return t.running[n-1].doing, 0
	}
	if k := t.last.doing.Kind; k == protocol.DoingCoding || k == protocol.DoingReading {
		if left := linger - now.Sub(t.endedAt); left > 0 {
			return t.last.doing, left
		}
	}
	return protocol.AgentDoing{Kind: protocol.DoingThinking, Since: t.endedAt}, 0
}

// noteToolLocked follows a tool call of the turn and pushes what it changes soon.
func (s *managerSink) noteToolLocked(row *protocol.TimelineRow) {
	if s.turnID == "" || s.over {
		return
	}
	s.doing.note(row, time.Now().UTC())
	s.pushDoingLaterLocked(0)
}

func (s *managerSink) pushDoingLaterLocked(after time.Duration) {
	if s.doing.timer == nil {
		s.doing.timer = time.AfterFunc(max(after, orDefault(s.mgr.doingPace.delay, doingPushDelay)), s.pushDoing)
	}
}

// pushDoing brings the agent's snapshot up to date with what the turn does and sends it to the clients. It holds s.mu until they have it, so the end of the turn, which locks it too, reaches them later.
func (s *managerSink) pushDoing() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doing.timer = nil
	if s.over {
		return
	}
	now, left := s.doing.at(time.Now().UTC(), orDefault(s.mgr.doingPace.linger, doingLinger))
	if left > 0 {
		s.pushDoingLaterLocked(left)
	}
	la := s.la
	la.mu.Lock()
	if la.deleted || la.snap.ActiveTurnID != s.turnID {
		la.mu.Unlock()
		return
	}
	if was := la.snap.Doing; was != nil && was.Kind == now.Kind {
		if was.Detail == now.Detail {
			la.mu.Unlock()
			return
		}
		now.Since = was.Since
	}
	if now.Since.IsZero() && la.snap.TurnStartedAt != nil {
		now.Since = *la.snap.TurnStartedAt
	}
	la.snap.Doing = &now
	snap := la.snap
	la.mu.Unlock()
	for {
		s.mgr.broadcastUpdate(snap)
		// A change saved meanwhile, such as a permission prompt, may have been sent first and must not stay hidden behind this snapshot.
		la.mu.Lock()
		newer := la.snap
		la.mu.Unlock()
		if newer.Sequence == snap.Sequence {
			return
		}
		snap = newer
	}
}

// doingOfTool says what a tool call does, from the detail its provider normalized.
func doingOfTool(item protocol.TimelineItem) (protocol.AgentDoingKind, string) {
	d := item.Detail
	// The detail of an MCP tool is a guess from its name: create_agent reads as a write.
	if d == nil || strings.HasPrefix(item.ToolName, "mcp__") {
		return protocol.DoingTool, protocol.PreviewText(item.ToolName)
	}
	switch d.Type {
	case protocol.ToolDetailShell:
		return doingOfShell(d.Command)
	case protocol.ToolDetailEdit:
		return protocol.DoingCoding, fileNames(d.FilePath)
	case protocol.ToolDetailWrite:
		// Tools such as TaskCreate read as a write too, without a file.
		if d.FilePath != "" {
			return protocol.DoingCoding, fileNames(d.FilePath)
		}
	case protocol.ToolDetailRead:
		return protocol.DoingReading, fileNames(d.FilePath)
	case protocol.ToolDetailSearch:
		return protocol.DoingReading, protocol.PreviewText(d.Query)
	case protocol.ToolDetailFetch:
		return protocol.DoingReading, protocol.PreviewText(d.URL)
	case protocol.ToolDetailSubAgent:
		return protocol.DoingWaiting, protocol.PreviewText(d.Description)
	}
	return protocol.DoingTool, protocol.PreviewText(item.ToolName)
}

// fileNames drops the directories of a path, or of several joined with commas. Paths come from the harness and may be Windows ones.
func fileNames(paths string) string {
	if paths == "" {
		return ""
	}
	names := strings.Split(paths, ", ")
	for i, p := range names {
		names[i] = path.Base(strings.ReplaceAll(p, `\`, "/"))
	}
	return protocol.PreviewText(strings.Join(names, ", "))
}
