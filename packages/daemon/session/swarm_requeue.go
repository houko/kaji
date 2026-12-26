//go:build !js

package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A swarm worker goes back to the queue when it fails or is paused for a more urgent task, and later goes on in the same session and worktree. What says that it runs again is the start of a turn, not the scheduler: whoever messages a waiting worker takes it out of the queue in the same step, under the session's lock, so it never goes on twice.

const (
	// swarmRetryDelay is the pause before a failed worker goes on; it doubles with every retry up to swarmRetryMaxDelay.
	swarmRetryDelay    = 30 * time.Second
	swarmRetryMaxDelay = 5 * time.Minute
	// swarmPausePatience is how long a worker on another host may still work after it was told to pause, before the pause counts as lost.
	swarmPausePatience = time.Minute
	// swarmDetailLimit bounds the detail of an entry in the swarm log.
	swarmDetailLimit = 300
	// swarmGoOnPrefix starts the ID of the message that lets a worker of this daemon go on.
	swarmGoOnPrefix = "swarm-go-on-"
)

// lastingErrors begin the errors that would only repeat, or that the user's limits ask for.
var lastingErrors = []string{"Stuck repeating the same call", "Turn time limit reached", "Turn cost limit reached", "Cost cap reached", "Budget used up"}

// SetSwarmRetryDelay changes the pause before the first retry of a failed swarm worker.
func (m *Manager) SetSwarmRetryDelay(d time.Duration) {
	m.orch.mu.Lock()
	m.orch.retryDelay = d
	m.orch.mu.Unlock()
}

// sentence makes one line of s that ends like a sentence.
func sentence(s string) string {
	// Fast path for short, already-collapsed ASCII ending in sentence punctuation.
	if len(s) <= swarmDetailLimit {
		ascii := true
		prevSpace := true
		clean := true
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c >= utf8.RuneSelf {
				ascii = false
				break
			}
			if c == ' ' {
				if prevSpace {
					clean = false
				}
				prevSpace = true
			} else if c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
				clean = false
				prevSpace = true
			} else {
				prevSpace = false
			}
		}
		if ascii && clean && !prevSpace {
			last := s[len(s)-1]
			if last == '.' || last == '!' || last == '?' {
				return s
			}
			return s + "."
		}
	}

	var b strings.Builder
	b.Grow(min(len(s)+1, swarmDetailLimit*2+4))
	runes := 0
	inSpace := true
	started := false
	truncated := false
	var lastRune rune
	for i := 0; i < len(s); {
		var r rune
		var sz int
		if s[i] < utf8.RuneSelf {
			c := s[i]
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
				inSpace = true
				i++
				continue
			}
			r, sz = rune(c), 1
		} else {
			r, sz = utf8.DecodeRuneInString(s[i:])
			if unicode.IsSpace(r) {
				inSpace = true
				i += sz
				continue
			}
		}
		if started && inSpace {
			if runes == swarmDetailLimit {
				truncated = true
				break
			}
			b.WriteByte(' ')
			runes++
		}
		if runes == swarmDetailLimit {
			truncated = true
			break
		}
		started = true
		inSpace = false
		b.WriteString(s[i : i+sz])
		lastRune = r
		runes++
		i += sz
	}
	if b.Len() == 0 {
		return ""
	}
	if truncated {
		b.WriteString("…")
		return b.String()
	}
	if lastRune == '.' || lastRune == '!' || lastRune == '?' || lastRune == '…' {
		return b.String()
	}
	b.WriteByte('.')
	return b.String()
}

// takeUpSwarmTask makes a queued task that ok accepts count as at work.
func (m *Manager) takeUpSwarmTask(subID string, ok func(store.SwarmTask) bool) bool {
	now := time.Now().UTC()
	resumed := false
	var sub store.FinishSubscription
	m.editSwarmTask(subID, func(s *store.FinishSubscription) bool {
		if s.Queued == nil || !ok(*s.Queued) {
			return false
		}
		t := *s.Queued
		resumed = t.Resume
		t.Starting, t.Resume, t.NotBefore, t.Waiting = false, false, nil, ""
		s.Task, s.Queued, s.StartedAt = &t, nil, &now
		sub = *s
		return true
	})
	if sub.ID == "" {
		return false
	}
	if resumed {
		m.NoteSwarmTask(sub, protocol.SwarmTaskResumed, "Its worker goes on in the same session and worktree.")
	} else {
		m.NoteSwarmTask(sub, protocol.SwarmTaskStarted, "It got a worker.")
	}
	return true
}

// swarmTurnBegan takes the task of a worker whose turn starts out of the queue, whoever asked for the turn. The caller holds the session's lock.
func (m *Manager) swarmTurnBegan(sessionID string) {
	for _, sub := range m.subsForChild(sessionID) {
		if sub.Queued != nil {
			m.takeUpSwarmTask(sub.ID, func(store.SwarmTask) bool { return true })
		}
	}
}

// swarmGoOnStale reports whether the message messageID lets a worker go on that somebody else already gave work, or that is not to go on any more. The task of a message that waited in the session's queue counts as at work since then. The caller holds the session's lock.
func (m *Manager) swarmGoOnStale(sessionID, messageID string, src *protocol.SessionMessageSource, queued bool) bool {
	return src != nil && strings.HasPrefix(messageID, swarmGoOnPrefix) && !slices.ContainsFunc(m.subsForChild(sessionID), func(s store.FinishSubscription) bool {
		if s.Queued == nil {
			return queued && !s.Done && s.Task != nil
		}
		return s.Queued.Resume && s.Queued.Starting
	})
}

// keepSwarmWorker forgets that a worker was to pause.
func (m *Manager) keepSwarmWorker(sessionID string) {
	for _, sub := range m.subsForChild(sessionID) {
		if sub.Pausing != nil {
			m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool { s.Pausing = nil; return true })
		}
	}
}

// cancelWaitingWorker ends the task of a worker that somebody stops while it waits to go on.
func (m *Manager) cancelWaitingWorker(sessionID string) {
	for _, sub := range m.subsForChild(sessionID) {
		if sub.Queued == nil || !sub.Queued.Resume {
			continue
		}
		if child, ok := m.Get(sessionID); ok {
			m.endSubscription(sub, child, finishNotice{reason: "was canceled", event: protocol.SessionNotificationErrored}, "")
		}
	}
}

// noteSwarmEnd writes the end of a task into the swarm log.
func (m *Manager) noteSwarmEnd(sub store.FinishSubscription, child protocol.SessionSnapshot, n finishNotice) {
	kind, detail := protocol.SwarmTaskFinished, "It "+n.reason
	switch {
	case n.budget != nil:
		kind, detail = protocol.SwarmTaskStopped, n.budget.Text()
	case n.event == protocol.SessionNotificationClosed || n.reason == "was canceled":
		kind = protocol.SwarmTaskCanceled
	case n.event == protocol.SessionNotificationErrored:
		kind = protocol.SwarmTaskFailed
		if n.reason == "errored" {
			detail = "Its worker failed"
			if n.retries > 0 {
				detail = fmt.Sprintf("Its worker failed %d times", n.retries+1)
			}
			if child.LastError != "" {
				detail += ": " + child.LastError
			}
		}
	}
	m.NoteSwarmTask(sub, kind, sentence(detail))
}

// sameAttempt reports whether a worker was neither paused nor let go on between two looks at its subscription.
func sameAttempt(a, b store.FinishSubscription) bool {
	starting := func(s store.FinishSubscription) bool { return s.Queued != nil && s.Queued.Starting }
	at := func(s store.FinishSubscription) time.Time {
		if s.StartedAt == nil {
			return time.Time{}
		}
		return *s.StartedAt
	}
	return (a.Queued == nil) == (b.Queued == nil) && starting(a) == starting(b) && at(a).Equal(at(b))
}

// retryable reports whether a worker that ended with err may succeed when it goes on. Limits, refused logins and conversations that are too long only repeat, and a used-up account has its own continuation.
func retryable(child protocol.SessionSnapshot, err error) bool {
	text := err.Error()
	if child.UsageLimit != nil || (child.Limits != nil && child.Limits.Stop.Holds()) || isBillingDepletionText(text) || isContextWindowExceeded(err) {
		return false
	}
	if _, limited := classifyUsageLimit(err, nil, time.Now()); limited || providers.IsRefusedError(text) {
		return false
	}
	return !slices.ContainsFunc(lastingErrors, func(s string) bool { return strings.HasPrefix(text, s) })
}

// retriesLeft reports whether the swarm of a task lets its worker fail once more.
func (m *Manager) retriesLeft(sub store.FinishSubscription) bool {
	m.orch.mu.RLock()
	defer m.orch.mu.RUnlock()
	sw, ok := m.orch.swarms[sub.GroupID]
	most := protocol.DefaultSwarmRetries
	if sw.Retries != nil {
		most = *sw.Retries
	}
	return ok && sw.Stop == nil && sub.Retries < most
}

// retryWorker puts a worker that failed back into the queue. False leaves its end to the caller. turnID is the turn that failed, "" when it is not known.
func (m *Manager) retryWorker(sub store.FinishSubscription, child protocol.SessionSnapshot, turnID string, err error) bool {
	if sub.Task == nil || !retryable(child, err) || !m.retriesLeft(sub) {
		return false
	}
	m.orch.mu.RLock()
	delay := min(m.orch.retryDelay<<sub.Retries, swarmRetryMaxDelay)
	m.orch.mu.RUnlock()
	return m.requeueWorker(sub, turnID, protocol.SwarmTaskRetry, sentence(fmt.Sprintf("Its worker failed and goes on in %s: %s", delay.Round(time.Second), child.LastError)), func(s *store.FinishSubscription, t *store.SwarmTask) bool {
		t.NotBefore = new(time.Now().UTC().Add(delay))
		s.Retries++
		return true
	})
}

// requeuePaused puts a worker whose turn was stopped for a more urgent task back into the queue. False means that somebody else stopped it.
func (m *Manager) requeuePaused(sub store.FinishSubscription, turnID string) bool {
	return m.requeueWorker(sub, turnID, protocol.SwarmTaskPreempted, "Its worker was paused for a task of higher priority and goes on when there is room.", func(s *store.FinishSubscription, _ *store.SwarmTask) bool { return s.Pausing != nil })
}

func (m *Manager) requeueWorker(sub store.FinishSubscription, turnID string, kind protocol.SwarmEventKind, detail string, edit func(*store.FinishSubscription, *store.SwarmTask) bool) bool {
	if sub.Task == nil {
		return false
	}
	if la, ok := m.lookup(sub.ChildSessionID); ok && sub.Remote == nil && turnID != "" {
		// The lock keeps a new turn from starting before the task is back in the queue, where that turn would look for it.
		la.mu.Lock()
		defer la.mu.Unlock()
		if a := la.snap.ActiveTurnID; la.lastTurnID != turnID || (a != "" && !strings.HasPrefix(a, compactTurnPrefix)) {
			// The end of the later turn speaks for the worker.
			return true
		}
	}
	m.orch.mu.Lock()
	cur, ok := m.orch.subs[sub.ID]
	sw, known := m.orch.swarms[cur.GroupID]
	if !ok || !known || sw.Stop != nil || cur.Done || cur.Queued != nil || cur.Task == nil || cur.ChildSessionID != sub.ChildSessionID {
		m.orch.mu.Unlock()
		return false
	}
	t := *cur.Task
	if !edit(&cur, &t) {
		m.orch.mu.Unlock()
		return false
	}
	t.Resume = true
	cur.Queued, cur.FollowingSince, cur.Pausing = &t, nil, nil
	m.stopFollowTimerLocked(cur.ID)
	m.orch.putSubLocked(cur)
	m.orch.mu.Unlock()
	_ = m.store.SaveFinishSubscription(cur)
	m.NoteSwarmTask(cur, kind, detail)
	// The listener looks at sessions, and this one may be locked here.
	go m.tellSwarm(cur.GroupID, cur.ChildSessionID)
	return true
}

// leaveLostHost gives the task of a worker whose host stays out of reach to a new worker elsewhere. False means that the task has to end with its host.
func (m *Manager) leaveLostHost(sub store.FinishSubscription) bool {
	t := cmp.Or(sub.Task, sub.Queued)
	if t == nil || t.Host != "" || sub.Remote == nil || !m.retriesLeft(sub) {
		return false
	}
	lost := *sub.Remote
	return m.restartSwarmTask(sub, fmt.Sprintf("%s has been out of reach for too long, so another worker starts over", lost.HostName), func(s *store.FinishSubscription) {
		if s.Earlier != "" {
			s.Earlier += " "
		}
		s.Earlier += fmt.Sprintf("An earlier attempt may be left on branch %s on %s.", s.Branch, lost.HostName)
	})
}

// restartSwarmTask queues a task for a new worker because the one it had is gone, which counts as a retry.
func (m *Manager) restartSwarmTask(sub store.FinishSubscription, why string, edit func(*store.FinishSubscription)) bool {
	var next store.FinishSubscription
	m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool {
		t := cmp.Or(s.Queued, s.Task)
		if t == nil || s.ChildSessionID != sub.ChildSessionID {
			return false
		}
		fresh := *t
		fresh.Starting, fresh.Resume, fresh.NotBefore, fresh.Waiting = false, false, nil, ""
		edit(s)
		s.Queued, s.Task, s.Remote, s.Branch = &fresh, nil, nil, ""
		s.StartedAt, s.Pausing, s.FollowingSince = nil, nil, nil
		s.ChildSessionID = "se-" + uuid.NewString()[:8]
		s.Retries++
		s.EarlierCostUSD, s.CostUSD = s.EarlierCostUSD+s.CostUSD, 0
		next = *s
		return true
	})
	if next.ID == "" {
		return false
	}
	m.NoteSwarmTask(next, protocol.SwarmTaskRetry, sentence(why))
	m.tellSwarm(sub.GroupID, sub.ChildSessionID)
	return true
}

// SetSwarmTaskWaiting notes why a queued task gets no worker now. The log hears of it when the reason changes.
func (m *Manager) SetSwarmTaskWaiting(subID, why string) {
	if why = sentence(why); why != "" {
		why = strings.ToUpper(why[:1]) + why[1:]
	}
	var sub store.FinishSubscription
	m.editSwarmTask(subID, func(s *store.FinishSubscription) bool {
		if s.Queued == nil || s.Queued.Starting || s.Queued.Waiting == why {
			return false
		}
		t := *s.Queued
		t.Waiting = why
		s.Queued = &t
		sub = *s
		return true
	})
	if sub.ID != "" {
		m.NoteSwarmTask(sub, protocol.SwarmTaskWaiting, why)
	}
}

// SwarmWorkers returns the workers of all swarms that are at work or just starting.
func (m *Manager) SwarmWorkers() []store.FinishSubscription {
	m.orch.mu.RLock()
	defer m.orch.mu.RUnlock()
	var out []store.FinishSubscription
	for _, sub := range m.orch.subs {
		if _, ok := m.orch.swarms[sub.GroupID]; ok && !sub.Done && ((sub.Queued == nil && sub.Task != nil) || (sub.Queued != nil && sub.Queued.Starting)) {
			out = append(out, sub)
		}
	}
	return out
}

// PauseSwarmTask stops the turn of a worker so that its place goes to a more urgent task. The end of the turn puts it back into the queue. It returns false for a worker that is not to be stopped now: one that waits for an answer would lose the question, and one between two turns has nothing to stop.
func (m *Manager) PauseSwarmTask(ctx context.Context, sub store.FinishSubscription) bool {
	pausing := func() bool {
		return m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool {
			if s.Queued != nil || s.Task == nil || s.Pausing != nil || s.ChildSessionID != sub.ChildSessionID {
				return false
			}
			s.Pausing = new(time.Now().UTC())
			return true
		})
	}
	if r := sub.Remote; r != nil {
		hosts := m.remoteSessions()
		if hosts == nil {
			return false
		}
		var res protocol.WaitForFinishResponse
		if err := hosts.Call(ctx, r.ServerID, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{SessionID: r.SessionID, TimeoutMs: 1}, &res); err != nil || !pausable(res.Session) || !pausing() {
			return false
		}
		// After an error nobody knows whether the host heard it. The watcher sees the turn end, or forgets the pause when it goes on.
		_ = hosts.Call(ctx, r.ServerID, protocol.MsgAbortSessionReq, map[string]string{"sessionId": r.SessionID}, nil)
		return true
	}
	la, ok := m.lookup(sub.ChildSessionID)
	if !ok {
		return false
	}
	la.mu.Lock()
	cancel := la.cancelTurn
	if cancel == nil || !pausable(la.snap) || !pausing() {
		la.mu.Unlock()
		return false
	}
	la.stoppedTurnID = la.snap.ActiveTurnID
	la.mu.Unlock()
	cancel()
	return true
}

// pausable reports whether stopping the turn of a session pauses it. Subagents that outlive the turn would start the next one themselves.
func pausable(a protocol.SessionSnapshot) bool {
	return a.Status == protocol.SessionStatusRunning && a.ActiveTurnID != "" && !strings.HasPrefix(a.ActiveTurnID, compactTurnPrefix) && len(a.PendingPermissions) == 0 && len(a.PendingQuestions) == 0 && !runsSubagents(a)
}

// ResumeSwarmTask lets a waiting worker go on with a message in its own session. After an error the task is still queued. It does nothing for a worker that somebody else already gave work.
func (m *Manager) ResumeSwarmTask(ctx context.Context, sub store.FinishSubscription) error {
	var cur store.FinishSubscription
	saved := m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool {
		if s.Queued == nil || !s.Queued.Resume || s.Queued.Starting || s.ChildSessionID != sub.ChildSessionID || m.orch.swarms[s.GroupID].Stop != nil {
			return false
		}
		t := *s.Queued
		t.Starting = true
		s.Queued = &t
		cur = *s
		return true
	})
	if cur.ID == "" {
		return nil
	}
	err := errors.New("its state could not be saved")
	var snap protocol.SessionSnapshot
	if saved {
		snap, err = m.sendGoOn(ctx, cur)
	}
	if err != nil {
		m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool {
			if s.Queued == nil || !s.Queued.Starting || s.ChildSessionID != cur.ChildSessionID {
				return false
			}
			t := *s.Queued
			t.Starting = false
			s.Queued = &t
			return true
		})
		return err
	}
	m.SwarmTaskStarted(sub.ID)
	if cur.Remote == nil && !protocol.SessionWorking(snap) && snap.Limits != nil && snap.Limits.Stop.Holds() {
		// The limit was reached while it waited, so no turn begins that could end.
		m.endSubscription(cur, snap, finishNotice{reason: heldReason(snap.Limits.Stop), event: protocol.SessionNotificationFinished, held: snap.Limits.Stop}, "")
	}
	return nil
}

func (m *Manager) sendGoOn(ctx context.Context, sub store.FinishSubscription) (protocol.SessionSnapshot, error) {
	why := "Kaji paused you to make room for a more urgent task, and now there is room for you again."
	if sub.Queued.NotBefore != nil {
		why = "Your last turn ended with an error, so Kaji lets you try again."
	}
	req := protocol.SendSessionMessageRequest{
		SessionID: sub.ChildSessionID,
		// A worker that failed at once may never have got its task.
		Text: why + " Go on where you stopped, without repeating what is done: your worktree and commits are as you left them. This was your task:\n\n" + sub.Queued.Prompt,
	}
	if sub.Remote == nil {
		req.ClientMessageID = swarmGoOnPrefix + uuid.NewString()[:8]
		lead, _ := m.Get(sub.CallerSessionID)
		return m.sendMessage(req, &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindMessage, SessionID: lead.ID, Title: lead.Title})
	}
	hosts := m.remoteSessions()
	if hosts == nil {
		return protocol.SessionSnapshot{}, errors.New(sub.Remote.HostName + " is not connected")
	}
	// The same attempt always has the same ID, so a message whose answer was lost is not taken twice.
	attempt := sub.CreatedAt
	if sub.StartedAt != nil {
		attempt = *sub.StartedAt
	}
	req.SessionID, req.ClientMessageID = sub.Remote.SessionID, fmt.Sprintf("swarm-%s-%d", sub.ID, attempt.UnixNano())
	err := hosts.Call(ctx, sub.Remote.ServerID, protocol.MsgSendSessionMsgReq, req, nil)
	if err != nil && strings.Contains(err.Error(), ErrRequestOutcomeUnknown.Error()) {
		// If it never arrived, the watcher finds the worker as it was and this ends like another failure.
		err = nil
	}
	return protocol.SessionSnapshot{}, err
}

// restoreQueued settles a task that was queued when the previous daemon stopped.
func (m *Manager) restoreQueued(sub store.FinishSubscription) {
	child, here := m.Get(sub.ChildSessionID)
	switch {
	case !sub.Queued.Resume && (here || sub.Remote != nil):
		m.takeUpSwarmTask(sub.ID, func(store.SwarmTask) bool { return true })
	case sub.Queued.Resume && sub.Remote == nil && !here:
		m.restartSwarmTask(sub, "The session of its worker is gone, so another one starts over", func(*store.FinishSubscription) {})
	case sub.Queued.Resume && sub.Remote == nil && (protocol.SessionWorking(child) || len(child.QueuedMessages) > 0 && sub.Queued.Starting):
		m.takeUpSwarmTask(sub.ID, func(store.SwarmTask) bool { return true })
	case sub.Queued.Starting:
		m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool {
			t := *s.Queued
			t.Starting = false
			s.Queued = &t
			if !t.Resume {
				s.Branch = ""
			}
			return true
		})
	}
}

// restoreWorker settles a worker of this daemon that was at work when the previous one stopped, unless it still is or goes on by itself.
func (m *Manager) restoreWorker(sub store.FinishSubscription) {
	child, ok := m.Get(sub.ChildSessionID)
	if sub.Remote != nil || sub.Task == nil || !ok {
		return
	}
	if protocol.SessionWorking(child) || child.Labels[resumeOnStartupLabel] == "true" {
		m.keepSwarmWorker(child.ID)
		return
	}
	if sub.Pausing != nil && m.requeuePaused(sub, "") {
		return
	}
	if child.Status != protocol.SessionStatusError && child.LastError != protocol.TurnCutByExitText {
		return
	}
	if !m.retryWorker(sub, child, "", errors.New(child.LastError)) {
		// Told once the daemon has started, as every message that a restart held up.
		time.AfterFunc(0, func() {
			// A caller that was cut off as well goes on only when the user says so.
			callerCut, _ := m.cutByExit(sub.CallerSessionID)
			m.endSubscription(sub, child, finishNotice{reason: "errored", event: protocol.SessionNotificationErrored, wait: callerCut}, "")
		})
	}
}
