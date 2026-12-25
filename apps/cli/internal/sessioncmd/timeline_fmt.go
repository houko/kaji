//go:build !js

package sessioncmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// matchesTimelineFilter mirrors Paseo's `logs --filter`: tools, text, errors, permissions, or a substring of the item type.
func matchesTimelineFilter(item protocol.TimelineItem, filter string) bool {
	if filter == "" {
		return true
	}
	return matchesNormalizedTimelineFilter(item, strings.ToLower(strings.TrimSpace(filter)))
}

func matchesNormalizedTimelineFilter(item protocol.TimelineItem, f string) bool {
	if f == "" {
		return true
	}
	switch f {
	case "tools":
		return item.Type == protocol.TimelineToolCall
	case "text":
		return item.Type == protocol.TimelineUserMessage || item.Type == protocol.TimelineAssistantMessage || item.Type == protocol.TimelineReasoning
	case "errors":
		return item.Type == protocol.TimelineError || (item.Type == protocol.TimelineNotification && item.Severity == "error")
	case "permissions":
		return item.ToolStatus == protocol.ToolCallWaiting || strings.Contains(strings.ToLower(string(item.Type)), "permission")
	default:
		return strings.Contains(strings.ToLower(string(item.Type)), f)
	}
}

// formatTimelineItem renders one timeline item as transcript text (without a trailing newline). It returns "" for items that have nothing to show.
func formatTimelineItem(item protocol.TimelineItem) string {
	text := strings.TrimSpace(item.Text)
	switch item.Type {
	case protocol.TimelineUserMessage:
		return "[User] " + text
	case protocol.TimelineAssistantMessage:
		return text
	case protocol.TimelineReasoning:
		if text == "" {
			return ""
		}
		return "[Thought] " + text
	case protocol.TimelineToolCall:
		return formatToolCall(item)
	case protocol.TimelineTodo:
		done := 0
		for _, t := range item.Todos {
			if t.Status == "completed" {
				done++
			}
		}
		return fmt.Sprintf("[Todo] %d/%d completed", done, len(item.Todos))
	case protocol.TimelineError:
		return "[Error] " + text
	case protocol.TimelineNotification:
		sev := item.Severity
		if sev == "" {
			sev = "info"
		}
		return fmt.Sprintf("[%s] %s", strings.ToUpper(sev[:1])+sev[1:], text)
	case protocol.TimelineProviderSwitch:
		return "[Provider] " + text
	case protocol.TimelineUsageResumed:
		return "[Usage restored] " + text
	case protocol.TimelineCompaction:
		if c := item.Compaction; c != nil {
			return "[Compaction] " + c.Summary(item.Streaming)
		}
		return "[Compaction] " + text
	case protocol.TimelineGoalTurn:
		if g := item.Goal; g != nil {
			return fmt.Sprintf("[Goal turn %d] %s", g.Turn, g.Objective)
		}
		return ""
	case protocol.TimelineGoalAchieved:
		if g := item.Goal; g != nil {
			return fmt.Sprintf("[Goal achieved · %d turns · %s] %s", g.Turns, (time.Duration(g.DurationMs) * time.Millisecond).Round(time.Second), g.Objective)
		}
		return ""
	default:
		if text == "" {
			return ""
		}
		return fmt.Sprintf("[%s] %s", item.Type, text)
	}
}

func formatToolCall(item protocol.TimelineItem) string {
	name := item.ToolName
	if name == "" {
		name = "tool"
	}
	status := string(item.ToolStatus)
	if status == "" {
		status = string(protocol.ToolCallRunning)
	}
	line := fmt.Sprintf("[Tool: %s] %s", name, status)
	if d := item.Detail; d != nil {
		target := cmdutil.FirstNonEmpty(d.Command, d.FilePath, d.Query, d.URL, d.Description)
		if target != "" {
			line += " " + cmdutil.OneLine(target, 120)
		}
	}
	return line
}

// timelineWriter streams live session events as a transcript (or NDJSON) without duplicating streamed text. Assistant and reasoning deltas are written as they arrive; the final update of an already streamed row is skipped, tool calls print once per status change, and another row that arrives again, as a prompt does with its checkpoint when its turn ends, prints only when its text changed.
type timelineWriter struct {
	w             io.Writer
	filter        string
	jsonLines     bool
	includeEvents bool

	openSeq    int64 // sequence of the text row currently streaming, 0 when none
	streamed   map[int64]bool
	toolStatus map[int64]protocol.ToolCallStatus
	printed    map[int64]string
}

func newTimelineWriter(w io.Writer, filter string, jsonLines, includeEvents bool) *timelineWriter {
	return &timelineWriter{
		w:             w,
		filter:        strings.ToLower(strings.TrimSpace(filter)),
		jsonLines:     jsonLines,
		includeEvents: includeEvents,
		streamed:      make(map[int64]bool),
		toolStatus:    make(map[int64]protocol.ToolCallStatus),
		printed:       make(map[int64]string),
	}
}

// closeChain ends an open streaming text line.
func (t *timelineWriter) closeChain() {
	if t.openSeq != 0 {
		if !t.jsonLines {
			_, _ = io.WriteString(t.w, "\n")
		}
		t.openSeq = 0
	}
}

// rendering is what a row looks like in this writer, without the checkpoints its prompt gets when the turn ends.
func (t *timelineWriter) rendering(item protocol.TimelineItem) string {
	if !t.jsonLines {
		return formatTimelineItem(item)
	}
	item.CheckpointRef, item.EndCheckpointRef, item.TurnDiff = "", "", nil
	b, _ := json.Marshal(item)
	return string(b)
}

func (t *timelineWriter) writeLine(s string) {
	if s == "" {
		return
	}
	_, _ = io.WriteString(t.w, s)
	_, _ = io.WriteString(t.w, "\n")
}

func (t *timelineWriter) emitItem(item protocol.TimelineItem) {
	if t.jsonLines {
		b, _ := json.Marshal(item)
		_, _ = t.w.Write(b)
		_, _ = io.WriteString(t.w, "\n")
		return
	}
	t.writeLine(formatTimelineItem(item))
}

func (t *timelineWriter) emitRendered(item protocol.TimelineItem, rendered string) {
	if !t.jsonLines {
		t.writeLine(rendered)
		return
	}
	if item.CheckpointRef == "" && item.EndCheckpointRef == "" && item.TurnDiff == nil {
		t.writeLine(rendered)
		return
	}
	t.emitItem(item)
}

// writeHistory prints already persisted rows, remembering which ones were complete so later stream updates do not repeat them.
func (t *timelineWriter) writeHistory(rows []protocol.TimelineRow) {
	for _, r := range rows {
		isText := r.Item.Type == protocol.TimelineAssistantMessage || r.Item.Type == protocol.TimelineReasoning
		if isText {
			t.streamed[r.Sequence] = true
			if matchesNormalizedTimelineFilter(r.Item, t.filter) {
				t.emitItem(r.Item)
			}
			continue
		}
		if r.Item.Type == protocol.TimelineToolCall {
			t.toolStatus[r.Sequence] = r.Item.ToolStatus
			if matchesNormalizedTimelineFilter(r.Item, t.filter) {
				t.emitItem(r.Item)
			}
			continue
		}
		rendered := t.rendering(r.Item)
		t.printed[r.Sequence] = rendered
		if matchesNormalizedTimelineFilter(r.Item, t.filter) {
			t.emitRendered(r.Item, rendered)
		}
	}
}

func (t *timelineWriter) handle(ev protocol.SessionStreamEvent) {
	switch ev.Type {
	case protocol.StreamTimeline:
		// A retired row takes back a message that did not reach its turn; it is printed again when it is sent.
		if ev.Row != nil && !ev.Row.Retired {
			t.handleRow(*ev.Row, ev.Delta)
		}
	case protocol.StreamTurnCompleted, protocol.StreamTurnCanceled:
		t.closeChain()
	case protocol.StreamTurnFailed:
		t.closeChain()
		if t.includeEvents && !t.jsonLines {
			fmt.Fprintf(t.w, "[Turn Failed] %s\n", ev.Error)
		}
	case protocol.StreamPermissionRequested:
		if t.includeEvents && ev.Permission != nil && !t.jsonLines {
			t.closeChain()
			fmt.Fprintf(t.w, "[Permission Required] %s (%s)\n", ev.Permission.ToolName, ev.Permission.ID)
			if d := cmdutil.FirstNonEmpty(ev.Permission.Description, ev.Permission.Command, ev.Permission.FilePath); d != "" {
				fmt.Fprintf(t.w, "  %s\n", cmdutil.OneLine(d, 200))
			}
		}
	case protocol.StreamPermissionResolved:
		if t.includeEvents && ev.Permission != nil && !t.jsonLines {
			t.closeChain()
			fmt.Fprintf(t.w, "[Permission %s]\n", cmdutil.OrDash(ev.Permission.Decision))
		}
	case protocol.StreamAttentionRequired:
		if t.includeEvents && !t.jsonLines {
			t.closeChain()
			fmt.Fprintf(t.w, "[Attention Required: %s]\n", ev.Reason)
		}
	}
}

func (t *timelineWriter) handleRow(row protocol.TimelineRow, delta string) {
	item := row.Item
	if !matchesNormalizedTimelineFilter(item, t.filter) {
		t.closeChain()
		return
	}
	isText := item.Type == protocol.TimelineAssistantMessage || item.Type == protocol.TimelineReasoning
	if isText && delta != "" {
		if t.openSeq != row.Sequence {
			t.closeChain()
			t.openSeq = row.Sequence
			if !t.jsonLines && item.Type == protocol.TimelineReasoning && !t.streamed[row.Sequence] {
				_, _ = io.WriteString(t.w, "[Thought] ")
			}
		}
		t.streamed[row.Sequence] = true
		if t.jsonLines {
			frag := item
			frag.Text = delta
			t.emitItem(frag)
			return
		}
		_, _ = io.WriteString(t.w, delta)
		return
	}
	if isText && t.streamed[row.Sequence] {
		// Final snapshot of a row whose text was already streamed.
		if t.openSeq == row.Sequence {
			t.closeChain()
		}
		return
	}
	t.closeChain()
	if item.Type == protocol.TimelineToolCall {
		if prev, seen := t.toolStatus[row.Sequence]; seen && prev == item.ToolStatus {
			return
		}
		t.toolStatus[row.Sequence] = item.ToolStatus
		t.emitItem(item)
		return
	}
	text := t.rendering(item)
	if prev, seen := t.printed[row.Sequence]; seen && prev == text {
		return
	}
	t.printed[row.Sequence] = text
	if isText {
		t.streamed[row.Sequence] = true
	}
	t.emitRendered(item, text)
}
