//go:build !js

package session

import (
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A turn that was stopped, or that the daemon's end cut off, leaves a transcript that says so: nothing in it still reads as running, and a TimelineTurnInterrupted row closes it.

// settleOpenRow marks a row its turn left unfinished as over and reports whether it was one.
func settleOpenRow(it *protocol.TimelineItem) bool {
	switch {
	case it.Type == protocol.TimelineToolCall && unfinishedTool(it.ToolStatus):
		it.ToolStatus = protocol.ToolCallCanceled
	case it.Streaming:
		it.Streaming = false
		if it.Compaction != nil {
			c := *it.Compaction
			c.Canceled = true
			it.Compaction = &c
		}
	default:
		return false
	}
	return true
}

func unfinishedTool(s protocol.ToolCallStatus) bool {
	return s == protocol.ToolCallRunning || s == protocol.ToolCallWaiting
}

// settleOpenRows settles the rows a turn that was cut short left unfinished, so the transcript stops showing them as in progress.
func (m *Manager) settleOpenRows(sessionID, turnID string) {
	rows, _, err := m.store.FetchTimelineTail(sessionID, turnStallToolScan, false)
	if err != nil {
		return
	}
	for _, row := range rows {
		if row.Item.TurnID != turnID || !settleOpenRow(&row.Item) || m.store.UpdateTimelineRow(row) != nil {
			continue
		}
		m.invalidateTimelineView(sessionID)
		m.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: sessionID, TurnID: turnID, Row: &row, Timestamp: time.Now().UTC()})
	}
}

// interruptedItem is the row that closes a turn cut short after it had run for took.
func interruptedItem(turnID, reason string, took time.Duration) protocol.TimelineItem {
	took = max(took, 0)
	text := "Stopped after " + max(took.Round(time.Second), time.Second).String()
	if reason == protocol.TurnInterruptedDaemonExit {
		text = protocol.TurnCutByExitText
	}
	return protocol.TimelineItem{Type: protocol.TimelineTurnInterrupted, ID: "end-" + uuid.NewString()[:8], TurnID: turnID, Text: text, Interrupted: reason, TurnDurationMs: took.Milliseconds()}
}

// recordStopped closes the transcript of a turn someone stopped.
func (m *Manager) recordStopped(saved protocol.SessionSnapshot, turnID string, startedAt *time.Time) {
	took := time.Duration(0)
	if startedAt != nil {
		took = time.Since(*startedAt)
	}
	row, err := m.store.AppendTimelineRow(saved.ID, saved.Epoch, interruptedItem(turnID, protocol.TurnInterruptedStopped, took))
	if err != nil {
		return
	}
	m.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: saved.ID, TurnID: turnID, Row: &row, Timestamp: row.Timestamp})
}

// settleCutTurn ends the turn that was running when the previous daemon went away and that no worker goes on with. The caller saves a. A turn the next daemon continues by itself, or whose work Studio starts again, needs no word about it.
func (m *Manager) settleCutTurn(a *protocol.SessionSnapshot) {
	turnID, startedAt := a.ActiveTurnID, a.TurnStartedAt
	a.Status = protocol.SessionStatusIdle
	a.ActiveTurnID = ""
	a.TurnStartedAt = nil
	a.PendingPermissions = nil
	a.PendingQuestions = nil
	reported := a.Labels[resumeOnStartupLabel] == "true" || a.Labels["kaji.bot_role"] == "studio"
	if turnID == "" {
		settleAttention(a, false, true, time.Now().UTC())
		return
	}
	rows, _ := m.store.TurnRows(a.ID, turnID)
	took := time.Duration(0)
	if len(rows) > 0 {
		if startedAt == nil {
			startedAt = &rows[0].Timestamp
		}
		took = rows[len(rows)-1].Timestamp.Sub(*startedAt)
	}
	for _, row := range rows {
		if settleOpenRow(&row.Item) {
			_ = m.store.UpdateTimelineRow(row)
		}
		// The daemon also went away between writing the row and saving the agent.
		reported = reported || row.Item.Type == protocol.TimelineTurnInterrupted
	}
	quiet := reported
	if !reported {
		item := interruptedItem(turnID, protocol.TurnInterruptedDaemonExit, took)
		if row, err := m.store.AppendTimelineRow(a.ID, a.Epoch, item); err == nil {
			a.LastSequence = row.Sequence
		}
		a.LastError = item.Text
		// The schedule records the run as interrupted itself.
		if run, ok, err := m.store.GetScheduleRun(a.Labels[protocol.LabelScheduleRun]); err == nil && ok && run.Status == protocol.ScheduleRunRunning {
			quiet = true
		}
	}
	settleAttention(a, !quiet, quiet, time.Now().UTC())
}
