//go:build !js

package session

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Stall watchdog timing, as Cindy's maker-core session (TURN_STALL_SLICE_MS, TURN_STALL_SUSPEND_GAP_MS, STALL_ABORT_RECOVERY_GRACE_MS, MAX_STALL_DIAGNOSTIC_TOOLS).
const (
	turnStallSlice          = 60 * time.Second
	turnStallSuspendGap     = 30 * time.Second
	turnStallAbortGrace     = 10 * time.Second
	maxStallDiagnosticTools = 5
	// turnStallToolScan bounds the timeline tail searched for tools still running when a turn stalls.
	turnStallToolScan = 200
)

// stallCounter measures how long a turn has gone without progress. Time is counted in wall-clock slices; a slice that overruns by more than the suspend gap spanned a system sleep and is not counted, so closing a laptop lid never stops a turn.
type stallCounter struct {
	limit      time.Duration
	slice      time.Duration
	suspendGap time.Duration
	sliceStart time.Time
	progressAt time.Time
	idle       time.Duration
}

func newStallCounter(limit, slice, suspendGap time.Duration, now time.Time) stallCounter {
	return stallCounter{limit: limit, slice: slice, suspendGap: suspendGap, sliceStart: now, progressAt: now}
}

// progress re-arms the counter.
func (c *stallCounter) progress(now time.Time) {
	c.idle = 0
	c.progressAt = now
}

// tick closes the slice that ends at now and reports whether the turn has gone without progress for the whole limit. A paused slice (the session waits for the user or for background work) is not counted.
func (c *stallCounter) tick(now time.Time, paused bool) bool {
	start := c.sliceStart
	c.sliceStart = now
	if paused || now.Sub(start) > c.slice+c.suspendGap {
		return false
	}
	from := start
	if c.progressAt.After(from) {
		from = c.progressAt
	}
	if d := now.Sub(from); d > 0 {
		c.idle += d
	}
	return c.idle >= c.limit
}

// turnStallWatch holds the stall watchdog of every running turn. The zero value is ready to use.
type turnStallWatch struct {
	mu sync.Mutex
	// minutes reads the daemon's turn_stall_minutes; nil uses protocol.DefaultTurnStallMinutes.
	minutes func() int
	turns   map[string]*turnWatchdog
	// active mirrors turns for lock-free reads on noteTurnProgress and LastProgressAt.
	active sync.Map // map[string]*turnWatchdog
	// minute, slice, suspendGap and grace default to the real durations; tests shrink them.
	minute, slice, suspendGap, grace time.Duration
}

// turnWatchdog watches one running turn of one session.
type turnWatchdog struct {
	sessionID string
	turnID    string
	minutes   int
	// settled is closed when the turn finishes.
	settled chan struct{}
	// finish settles the turn with the watchdog's error when its provider does not return.
	finish func(error)
	// counter and seenSeq are guarded by turnStallWatch.mu; progressNano and progressSeq are updated atomically.
	counter      stallCounter
	seenSeq      uint64
	progressNano atomic.Int64
	progressSeq  atomic.Uint64
}

// turnStalledError ends a turn the stall watchdog stopped. It does not wrap context.Canceled, so the turn settles as failed rather than canceled.
type turnStalledError struct {
	minutes int
	tools   []string
}

func (e *turnStalledError) Error() string {
	msg := fmt.Sprintf("No progress for %d min — turn stopped", e.minutes)
	if len(e.tools) > 0 {
		msg += " (in-flight tools: " + strings.Join(e.tools, ", ") + ")"
	}
	return msg
}

// SetTurnStallMinutes registers the source of the daemon's turn_stall_minutes; it is read when each turn starts.
func (m *Manager) SetTurnStallMinutes(fn func() int) {
	m.stall.mu.Lock()
	m.stall.minutes = fn
	m.stall.mu.Unlock()
}

// LastProgressAt reports when the session's running turn last made progress; ok is false when no watched turn is running.
func (m *Manager) LastProgressAt(sessionID string) (at time.Time, ok bool) {
	v, ok := m.stall.active.Load(sessionID)
	if !ok {
		return time.Time{}, false
	}
	w := v.(*turnWatchdog)
	return time.Unix(0, w.progressNano.Load()).UTC(), true
}

// wallNow strips the monotonic reading, so elapsed time includes any system sleep.
func wallNow() time.Time { return time.Now().Round(0) }

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// watchTurn starts the stall watchdog of a turn that just started; override is the sender's per-turn limit in minutes.
func (m *Manager) watchTurn(la *liveSession, sessionID, turnID string, override *int) {
	m.watchTurnWith(la, sessionID, turnID, override, func(cause error) { m.finishTurn(la, turnID, nil, cause) })
}

// watchCompaction is watchTurn for a compaction, which holds the session's turn slot but settles through finishCompaction.
func (m *Manager) watchCompaction(la *liveSession, sessionID, turnID string, row protocol.TimelineRow, startedAt time.Time) {
	m.watchTurnWith(la, sessionID, turnID, nil, func(cause error) { m.finishCompaction(la, turnID, row, startedAt, nil, cause) })
}

func (m *Manager) watchTurnWith(la *liveSession, sessionID, turnID string, override *int, finish func(error)) {
	m.stall.mu.Lock()
	defer m.stall.mu.Unlock()
	minutes := protocol.DefaultTurnStallMinutes
	switch {
	case override != nil:
		minutes = *override
	case m.stall.minutes != nil:
		minutes = m.stall.minutes()
	}
	if old := m.stall.turns[sessionID]; old != nil {
		delete(m.stall.turns, sessionID)
		m.stall.active.Delete(sessionID)
		close(old.settled)
	}
	if minutes <= 0 {
		return
	}
	now := wallNow()
	limit := time.Duration(minutes) * orDefault(m.stall.minute, time.Minute)
	slice := orDefault(m.stall.slice, turnStallSlice)
	w := &turnWatchdog{
		sessionID: sessionID,
		turnID:    turnID,
		minutes:   minutes,
		settled:   make(chan struct{}),
		finish:    finish,
		counter:   newStallCounter(limit, slice, orDefault(m.stall.suspendGap, turnStallSuspendGap), now),
	}
	w.progressNano.Store(now.UnixNano())
	if m.stall.turns == nil {
		m.stall.turns = make(map[string]*turnWatchdog)
	}
	m.stall.turns[sessionID] = w
	m.stall.active.Store(sessionID, w)
	go m.runStallWatchdog(la, w, slice, orDefault(m.stall.grace, turnStallAbortGrace))
}

// noteTurnProgress re-arms the session's stall watchdog. Every stream event counts as progress; usage and snapshot updates do not travel as stream events, so those heartbeats never keep a hung turn alive.
func (m *Manager) noteTurnProgress(sessionID string) {
	if v, ok := m.stall.active.Load(sessionID); ok {
		w := v.(*turnWatchdog)
		w.progressNano.Store(time.Now().UnixNano())
		w.progressSeq.Add(1)
	}
}

// settleTurnWatch stops the watchdog of a finished turn.
func (m *Manager) settleTurnWatch(sessionID, turnID string) {
	m.stall.mu.Lock()
	defer m.stall.mu.Unlock()
	if w := m.stall.turns[sessionID]; w != nil && w.turnID == turnID {
		delete(m.stall.turns, sessionID)
		m.stall.active.Delete(sessionID)
		close(w.settled)
	}
}

func (m *Manager) runStallWatchdog(la *liveSession, w *turnWatchdog, slice, grace time.Duration) {
	t := time.NewTimer(slice)
	defer t.Stop()
	for {
		select {
		case <-w.settled:
			return
		case <-t.C:
		}
		paused := m.stallPaused(la, w.sessionID)
		m.stall.mu.Lock()
		if seq := w.progressSeq.Load(); seq != w.seenSeq {
			w.seenSeq = seq
			w.counter.progress(time.Unix(0, w.progressNano.Load()))
		}
		expired := w.counter.tick(wallNow(), paused)
		m.stall.mu.Unlock()
		if expired {
			m.abortStalledTurn(la, w, grace)
			return
		}
		t.Reset(slice)
	}
}

// stallPaused reports whether the session is waiting on something that legitimately produces no events: the user (a permission, question or plan review) or background work.
func (m *Manager) stallPaused(la *liveSession, sessionID string) bool {
	la.mu.Lock()
	waiting := len(la.snap.PendingPermissions) > 0 || len(la.snap.PendingQuestions) > 0
	la.mu.Unlock()
	return waiting || backgroundWorkKeepsBusy(m.bg.list(sessionID))
}

// abortStalledTurn stops a stalled turn with its stall error.
func (m *Manager) abortStalledTurn(la *liveSession, w *turnWatchdog, grace time.Duration) {
	stallErr := &turnStalledError{minutes: w.minutes, tools: m.inFlightToolNames(w.sessionID, w.turnID)}
	m.stopTurn(la, w.sessionID, w.turnID, w.settled, func() { m.settleTurnWatch(w.sessionID, w.turnID) }, w.finish, grace, stallErr)
}

// stopTurn ends a turn a watchdog gave up on, so it settles with cause however the provider returns: it aborts the turn like the user would, and if the provider has not returned after the grace period it closes the provider session so the next send starts fresh, then settles the turn itself with finish. settled closes when the turn finishes; settle releases the watchdog when the turn is already gone.
func (m *Manager) stopTurn(la *liveSession, sessionID, turnID string, settled <-chan struct{}, settle func(), finish func(error), grace time.Duration, cause error) {
	la.mu.Lock()
	if la.deleted || la.snap.ActiveTurnID != turnID {
		la.mu.Unlock()
		// The turn settled already, or its session was deleted while the provider hangs; either way the watchdog is done.
		settle()
		return
	}
	la.stalledTurnID = turnID
	la.stallErr = cause
	providerID := la.snap.Provider
	la.mu.Unlock()

	_ = m.Abort(sessionID)
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-settled:
		return
	case <-timer.C:
	}
	la.mu.Lock()
	gone := la.deleted || la.snap.ActiveTurnID != turnID
	la.mu.Unlock()
	if gone {
		settle()
		return
	}
	m.releaseProviderSession(sessionID, providerID)
	finish(cause)
}

// inFlightToolRows returns the tool rows of the turn that never finished, newest first.
func (m *Manager) inFlightToolRows(sessionID, turnID string) []protocol.TimelineRow {
	rows, _, err := m.store.FetchTimelineTail(sessionID, turnStallToolScan, false)
	if err != nil {
		return nil
	}
	var out []protocol.TimelineRow
	for _, r := range rows {
		it := r.Item
		if it.Type != protocol.TimelineToolCall || it.TurnID != turnID {
			continue
		}
		if it.ToolStatus == protocol.ToolCallRunning || it.ToolStatus == protocol.ToolCallWaiting {
			out = append(out, r)
		}
	}
	return out
}

// inFlightToolNames lists up to maxStallDiagnosticTools distinct tools of the turn that never finished.
func (m *Manager) inFlightToolNames(sessionID, turnID string) []string {
	var names []string
	seen := map[string]bool{}
	for _, r := range m.inFlightToolRows(sessionID, turnID) {
		name := r.Item.ToolName
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
		if len(names) == maxStallDiagnosticTools {
			break
		}
	}
	return names
}

// cancelStalledTools marks the tool calls a stalled turn left running as canceled, so the transcript stops showing them as in progress after the turn was stopped.
func (m *Manager) cancelStalledTools(sessionID, turnID string) {
	for _, r := range m.inFlightToolRows(sessionID, turnID) {
		r.Item.ToolStatus = protocol.ToolCallCanceled
		if err := m.store.UpdateTimelineRow(r); err != nil {
			continue
		}
		m.invalidateTimelineView(sessionID)
		row := r
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTimeline,
			SessionID: sessionID,
			TurnID:    turnID,
			Row:       &row,
			Timestamp: time.Now().UTC(),
		})
	}
}

// turnErrAfterStall returns the stall error of a turn the watchdog stopped, else err.
func turnErrAfterStall(la *liveSession, turnID string, err error) error {
	la.mu.Lock()
	defer la.mu.Unlock()
	if la.stalledTurnID == turnID {
		return la.stallErr
	}
	return err
}

// turnErrorItem is the timeline row of a failed turn; a turn the stall watchdog, the repeat guard or a turn limit stopped carries its code and details for localized rendering.
func turnErrorItem(turnID string, turnErr error) protocol.TimelineItem {
	item := protocol.TimelineItem{Type: protocol.TimelineError, TurnID: turnID, Text: turnErr.Error()}
	switch e := turnErr.(type) {
	case *turnStalledError:
		item.ErrorCode = protocol.ErrorCodeTurnStalled
		item.Stall = &protocol.TurnStall{Minutes: e.minutes, InFlightTools: e.tools}
	case *turnRepeatedError:
		repeat := e.repeat
		item.ErrorCode = protocol.ErrorCodeTurnRepeated
		item.Repeat = &repeat
	case *turnLimitError:
		lim := e.limit
		item.ErrorCode = protocol.ErrorCodeTurnLimit
		item.Limit = &lim
	}
	return item
}
