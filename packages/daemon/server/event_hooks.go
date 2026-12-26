//go:build !js

package server

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// eventHookIdleDelay is how long a session must stay idle before the webhook says so: between a turn and the queued message, goal turn or compaction that follows it, the session reads as idle for a moment.
	eventHookIdleDelay = time.Second
	// eventHookCloseGrace is how long a closing daemon still sends queued events.
	eventHookCloseGrace = 2 * time.Second
	// eventLogSize is how many events a control center can catch up on after its link dropped.
	eventLogSize = 1024
)

// eventHooks turns what sessions and the host do into events. They go to the outbound webhook (protocol.EventWebhookConfig) and, through a log, to the control centers: this daemon's own, and those of the daemons that watch it over their link. The task ledger records them too.
type eventHooks struct {
	d      *Daemon
	sender *eventhooks.Sender
	unsub  func()
	// stopLog ends the goroutine that reads the rollout log, and logDone waits for it.
	stopLog context.CancelFunc
	logDone sync.WaitGroup

	// mu is taken before logMu.
	mu       sync.Mutex
	sessions map[string]protocol.ControlSession
	// idle holds the timers of sessions that turned idle but are not reported yet.
	idle map[string]*time.Timer

	// load is the last reported pressure, nil before the first.
	load *protocol.HookHost

	logMu    sync.Mutex
	closed   bool
	epoch    string
	seq      int64
	log      [eventLogSize]protocol.ControlEvent
	logHead  int
	logLen   int
	watchers map[*wsClient]struct{}
}

// startEventHooks follows the sessions from their current state on, so a daemon start reports no changes by itself. It runs without a configured webhook too, as one can be set at any time.
func (d *Daemon) startEventHooks(cut []session.TurnSettled) {
	h := &eventHooks{
		d:        d,
		sender:   eventhooks.New(d.cfgMgr.ServerID(), filepath.Join(d.cfgMgr.HomeDir(), "event-webhook-queue.json"), func() protocol.EventWebhookConfig { return d.cfgMgr.Config().EventWebhook }, d.logger()),
		sessions: map[string]protocol.ControlSession{},
		idle:     map[string]*time.Timer{},
		epoch:    uuid.NewString(),
		watchers: map[*wsClient]struct{}{},
	}
	cuts := map[string]*protocol.HookPromptCut{}
	for _, ev := range cut {
		cuts[ev.Session.ID] = &protocol.HookPromptCut{At: time.Now().UTC(), Queued: len(ev.Session.QueuedMessages)}
	}
	for _, snap := range d.sessions.List("", true) {
		if snap.Archived {
			h.sessions[snap.ID] = protocol.ControlSession{HookSession: hookSessionBase(snap), State: protocol.HookStateArchived}
			continue
		}
		s := d.controlSession(snap)
		if s.Cut = cuts[snap.ID]; s.Cut != nil {
			// A control center finds it in the state of the session, since nobody is linked yet.
			h.sender.Emit(protocol.HookEvent{Type: protocol.HookSessionPromptCut, Session: &s.HookSession, State: s.State, Cut: s.Cut})
		}
		h.sessions[snap.ID] = s
	}
	d.eventHooks, d.tasks = h, newTaskLedger(d)
	d.hostEvents = newHostEvents(d)
	d.control = newControlCenter(d, h.activeSessionsLocked())
	// Before the first event, which can ask for a repository to be read.
	d.startPullRequestEvents()
	h.unsub = d.sessions.Subscribe("event-hooks", session.Listener{
		OnSessionUpdate: func(snap protocol.SessionSnapshot) {
			h.sessionChanged(snap.ID, false)
			d.tasks.touch(snap.ID)
		},
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			d.tasks.streamed(ev)
			if ev.Type != protocol.StreamTurnStarted {
				return
			}
			if snap, ok := d.sessions.Get(ev.SessionID); ok {
				h.publish(protocol.HookEvent{Type: protocol.HookSessionStarted, Session: new(d.hookSession(snap)), Turn: &protocol.HookTurn{ID: ev.TurnID}})
			}
		},
		OnTurnSettled: h.turnSettled,
		OnSwarm:       d.hostEvents.swarmEvent,
		OnDeleted: func(sessionID string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.stopIdleLocked(sessionID)
			s, ok := h.sessions[sessionID]
			delete(h.sessions, sessionID)
			// A deleted session is as gone as an archived one.
			if ok && s.State != protocol.HookStateArchived {
				h.sender.Emit(protocol.HookEvent{Type: protocol.HookSessionArchived, Session: &s.HookSession, State: protocol.HookStateArchived, PreviousState: s.State})
				h.record(protocol.HookEvent{Type: protocol.HookSessionState, Session: &s.HookSession, State: protocol.HookStateArchived, PreviousState: s.State}, false)
			}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	h.stopLog = cancel
	h.logDone.Go(func() { h.followRolloutLog(ctx) })
}

// close stops the events. The daemon calls it before it stops anything else, so the turns that a restart interrupts are not reported as ended.
func (h *eventHooks) close() {
	h.stopLog()
	h.logDone.Wait()
	h.d.pulls.close()
	h.unsub()
	h.mu.Lock()
	for id := range h.idle {
		h.stopIdleLocked(id)
	}
	h.mu.Unlock()
	h.logMu.Lock()
	h.closed = true
	h.logMu.Unlock()
	h.d.tasks.close()
	// Both webhooks get the same time.
	var wg sync.WaitGroup
	wg.Go(h.d.control.close)
	h.sender.Close(eventHookCloseGrace)
	wg.Wait()
}

// publish sends ev to the event webhook and to the control centers.
func (h *eventHooks) publish(ev protocol.HookEvent) { h.record(ev, true) }

// record logs ev and passes it to the control centers, and to the event webhook if webhook is set.
func (h *eventHooks) record(ev protocol.HookEvent, webhook bool) {
	h.logMu.Lock()
	defer h.logMu.Unlock()
	if h.closed {
		return
	}
	h.seq++
	if ev.ID == "" {
		ev.ID, ev.Time = uuid.NewString(), time.Now().UTC()
	}
	if webhook {
		h.sender.Emit(ev)
	}
	ce := protocol.ControlEvent{Epoch: h.epoch, Sequence: h.seq, Event: ev}
	if h.logLen < eventLogSize {
		h.log[(h.logHead+h.logLen)%eventLogSize] = ce
		h.logLen++
	} else {
		h.log[h.logHead] = ce
		h.logHead = (h.logHead + 1) % eventLogSize
	}
	if ev.Type != protocol.HookPRMerged {
		// This daemon's center hears of a merge from the watcher of the repositories, which sends it once.
		h.d.control.localEvent(ev)
	}
	h.d.tasks.event(ev)
	if len(h.watchers) == 0 {
		return
	}
	var envBytes []byte
	for c := range h.watchers {
		c.mu.Lock()
		gone := c.closed
		c.mu.Unlock()
		if gone {
			delete(h.watchers, c)
			continue
		}
		if envBytes == nil {
			var err error
			envBytes, err = marshalSessionEvent(protocol.MsgControlEvent, ce)
			if err != nil {
				return
			}
		}
		c.enqueue(websocket.MessageText, envBytes)
	}
}

// watch sends client every event from now on. The state and the missed events in the answer end where those begin.
func (h *eventHooks) watch(client *wsClient, req protocol.ControlWatchRequest) protocol.ControlWatchResponse {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logMu.Lock()
	defer h.logMu.Unlock()
	h.watchers[client] = struct{}{}
	res := protocol.ControlWatchResponse{Epoch: h.epoch, Sequence: h.seq, Sessions: h.activeSessionsLocked(), Load: h.load, GC: h.d.gc.lastFreed(), Progress: true}
	missed := h.seq - req.After
	if req.Epoch == h.epoch && missed >= 0 && missed <= int64(h.logLen) {
		res.Resumed = true
		if missed > 0 {
			n := int(missed)
			res.Missed = make([]protocol.ControlEvent, 0, n)
			start := (h.logHead + h.logLen - n) % eventLogSize
			if start+n <= eventLogSize {
				res.Missed = append(res.Missed, h.log[start:start+n]...)
			} else {
				res.Missed = append(res.Missed, h.log[start:]...)
				res.Missed = append(res.Missed, h.log[:n-(eventLogSize-start)]...)
			}
		}
	}
	return res
}

func (h *eventHooks) activeSessionsLocked() []protocol.ControlSession {
	out := []protocol.ControlSession{}
	for _, s := range h.sessions {
		if s.State != protocol.HookStateArchived {
			out = append(out, s)
		}
	}
	return out
}

// stateOf is the last reported state of a session, empty for one that is not known.
func (h *eventHooks) stateOf(sessionID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessions[sessionID].State
}

func (h *eventHooks) stopIdleLocked(sessionID string) {
	if t := h.idle[sessionID]; t != nil {
		t.Stop()
		delete(h.idle, sessionID)
	}
}

func hookSessionBase(a protocol.SessionSnapshot) protocol.HookSession {
	return protocol.HookSession{ID: a.ID, Title: a.Title, WorkspaceID: a.WorkspaceID, ParentSessionID: a.ParentSessionID, Provider: a.Provider, Model: a.Model, Kept: keptOf(a)}
}

func keptOf(a protocol.SessionSnapshot) *protocol.SessionKept {
	if a.Finish == nil || a.Archived {
		return nil
	}
	return a.Finish.Kept
}

func sameKept(a, b *protocol.SessionKept) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func (d *Daemon) controlSession(a protocol.SessionSnapshot) protocol.ControlSession {
	return protocol.ControlSession{HookSession: d.hookSession(a), State: protocol.SessionHookState(a), NeedsInputSince: protocol.SessionHookNeedsInputSince(a), Requests: d.askedNeeds(a), Progress: a.Progress, ProgressAt: sessionProgressAt(a)}
}

// newRequests are the permission requests of next that last did not have yet.
func newRequests(last, next []protocol.ControlNeed) (out []protocol.ControlNeed) {
	for _, n := range next {
		if n.Kind == protocol.NeedApproval && !slices.ContainsFunc(last, func(l protocol.ControlNeed) bool { return l.RequestID == n.RequestID }) {
			out = append(out, n)
		}
	}
	return out
}

func sameRequests(a, b []protocol.ControlNeed) bool {
	return slices.EqualFunc(a, b, func(x, y protocol.ControlNeed) bool { return x.RequestID == y.RequestID })
}

// sessionProgressAt is the last sign of progress that a session's record tells of.
func sessionProgressAt(a protocol.SessionSnapshot) *time.Time {
	at := a.Progress.UpdatedAt()
	if at.Before(a.CreatedAt) {
		at = a.CreatedAt
	}
	if a.TurnStartedAt != nil && a.TurnStartedAt.After(at) {
		at = *a.TurnStartedAt
	}
	return &at
}

func (h *eventHooks) turnSettled(ev session.TurnSettled) {
	typ, turn := protocol.HookSessionFinished, &protocol.HookTurn{ID: ev.TurnID, Outcome: protocol.HookTurnCompleted, Continues: ev.Continues}
	switch {
	case ev.Failed:
		typ, turn.Outcome, turn.Error = protocol.HookSessionFailed, protocol.HookTurnFailed, ev.Session.LastError
	case ev.Canceled:
		turn.Outcome = protocol.HookTurnCanceled
	}
	h.publish(protocol.HookEvent{Type: typ, Session: new(h.d.hookSession(ev.Session)), Turn: turn})
}

// sessionChanged reports the session's state when it is another than the last reported one, and its progress when that changed. A session that came to rest is reported once it stayed so for eventHookIdleDelay (settled).
func (h *eventHooks) sessionChanged(sessionID string, settled bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// An older snapshot can arrive last, as in wireUpdateGate; the session's current one decides.
	snap, ok := h.d.sessions.Get(sessionID)
	if !ok {
		return
	}
	last, known := h.sessions[sessionID]
	prev, state := last.State, protocol.SessionHookState(snap)
	rests := state == protocol.HookStateDone || state == protocol.HookStateWaitingInput
	if known && rests && state != prev && !settled {
		if h.idle[sessionID] == nil {
			h.idle[sessionID] = time.AfterFunc(eventHookIdleDelay, func() { h.sessionChanged(sessionID, true) })
		}
		return
	}
	h.stopIdleLocked(sessionID)
	next := h.d.controlSession(snap)
	next.State = state
	if state != protocol.HookStateRunning {
		next.Cut = last.Cut
	}
	ev := protocol.HookEvent{Type: protocol.HookSessionState, Session: &next.HookSession, State: state, PreviousState: prev, NeedsInputSince: next.NeedsInputSince, Progress: next.Progress}
	if state == protocol.HookStateNeedsInput {
		ev.Needs = protocol.WithAges(next.AllNeeds(), time.Now())
	}
	// A control center finds these two out by itself, also about what happened while it did not hear of the host.
	switch {
	case !known && state != protocol.HookStateArchived:
		h.sender.Emit(protocol.HookEvent{Type: protocol.HookSessionCreated, Session: &next.HookSession, State: state})
	case known && state == protocol.HookStateArchived && prev != state:
		h.sender.Emit(protocol.HookEvent{Type: protocol.HookSessionArchived, Session: &next.HookSession, State: state, PreviousState: prev})
	}
	for _, n := range newRequests(last.Requests, next.Requests) {
		// After the state, which the session is in because of it.
		defer h.publish(protocol.HookEvent{Type: protocol.HookSessionPermission, Session: &next.HookSession, State: state, NeedsInputSince: &n.Since, Needs: protocol.WithAges([]protocol.ControlNeed{n}, time.Now())})
	}
	if last.ProgressAt != nil && last.ProgressAt.After(*next.ProgressAt) {
		next.ProgressAt = last.ProgressAt
	}
	progressed := known && !next.Progress.Equal(last.Progress)
	if progressed {
		defer h.publishProgress(ev, last.Progress)
	}
	if state == prev {
		if progressed {
			h.sessions[sessionID] = next
		}
		// Only control centers show why a finished session is kept, and count how long the oldest open request waits.
		if !sameKept(next.Kept, last.Kept) || state == protocol.HookStateNeedsInput && (!sameTime(next.NeedsInputSince, last.NeedsInputSince) || !sameRequests(next.Requests, last.Requests)) {
			h.sessions[sessionID] = next
			h.record(ev, false)
		}
		return
	}
	if known {
		// What ended or began is a sign of progress too.
		next.ProgressAt = new(time.Now().UTC())
	}
	h.sessions[sessionID] = next
	h.publish(ev)
	if known && state == protocol.HookStateDone {
		ev.Type = protocol.HookSessionIdle
		h.publish(ev)
	}
}

// publishProgress sends session.progress for the session of ev, a session.state event. A pull request that the session names for the first time is linked to it as if the daemon had seen it being opened.
func (h *eventHooks) publishProgress(ev protocol.HookEvent, last *protocol.SessionProgress) {
	if p := ev.Progress; p != nil && p.PullRequest != "" && (last == nil || last.PullRequest != p.PullRequest) && h.d.cr != nil {
		go h.d.cr.followOpenedChangeRequest(ev.Session.ID, p.PullRequest)
	}
	ev.Type, ev.PreviousState = protocol.HookSessionProgress, ""
	if before, now := phaseOf(last), phaseOf(ev.Progress); now != "" && now != before {
		// The control centers compare the phases themselves.
		phase := ev
		phase.Type, phase.PreviousPhase = protocol.HookSessionPhase, before
		h.sender.Emit(phase)
	}
	h.publish(ev)
}

// hostPressure reports a sample of the resource monitor when the kind or the severity of the pressure changed. The monitor calls it one sample at a time.
func (h *eventHooks) hostPressure(p *protocol.HostPressure) {
	next := &protocol.HookHost{Level: protocol.PressureNone, Pressure: p}
	if p != nil {
		next.Level = p.Severity
	}
	h.mu.Lock()
	last := h.load
	h.mu.Unlock()
	if last == nil {
		last = &protocol.HookHost{Level: protocol.PressureNone}
	}
	if next.Level == last.Level && pressureKind(p) == pressureKind(last.Pressure) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	next.Machine = h.d.resources.MachineStatus(ctx)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.load = next
	h.publish(protocol.HookEvent{Type: protocol.HookHostPressure, Host: next})
}

func sameTime(a, b *time.Time) bool {
	return a == b || a != nil && b != nil && a.Equal(*b)
}

func pressureKind(p *protocol.HostPressure) string {
	if p == nil {
		return ""
	}
	return p.Kind
}
