//go:build !js

package session

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Agents repeat a failed request themselves for a minute or so and then give up. A turn that ends this way is tried again after a longer wait, up to turn_retries times in a row. This happens inside the turn, so the session keeps running for everything that waits for it: its goal, its queue, a schedule, a parent session (after Alma's generation retry).

const (
	turnRetryFirstWait = 15 * time.Second
	turnRetryMaxWait   = 4 * time.Minute
	// turnRetryTotal times turn_retries is the most tries of one turn, however much each of them got done.
	turnRetryTotal = 4
	// turnRetryErrorLimit bounds the agent's error text in the row.
	turnRetryErrorLimit = 300
)

// turnRetryPrompt continues a turn that already said or did something; the agent has the rest of the turn in its conversation.
const turnRetryPrompt = "The last request to the model failed for a passing reason, and the connection should work again. Continue where you left off, without repeating what is already done."

// accountLimitText matches a used-up account, as opposed to a rate limit that clears in moments.
var accountLimitText = regexp.MustCompile(`(?i)usage[ _-]?limit|hit your`)

// turnRetryWait is the pause before the attempt-th try in a row.
func turnRetryWait(attempt int) time.Duration {
	return min(turnRetryFirstWait<<(attempt-1), turnRetryMaxWait)
}

// passingFailure reports whether a turn that ended with err may succeed when it is simply tried again. A usage limit has its own continuation at the reset, but a rate limit that names no reset is worth a try.
func (m *Manager) passingFailure(la *liveSession, err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, providers.ErrTurnDetached) || billingDepletionText.MatchString(err.Error()) {
		return false
	}
	in := m.usageLimitInputs()
	la.mu.Lock()
	provider, windows := la.snap.Provider, la.usage.windows
	la.mu.Unlock()
	if in.windows != nil {
		windows = mergeUsageWindows(in.windows(provider), windows)
	}
	if resetAt, limited := classifyUsageLimit(err, windows, time.Now()); limited {
		return resetAt.IsZero() && !accountLimitText.MatchString(err.Error())
	}
	return providers.IsPassingError(err.Error())
}

// runProviderTurn runs a turn on prov and tries it again after passing failures. The result covers all tries.
func (m *Manager) runProviderTurn(ctx context.Context, la *liveSession, prov providers.Provider, req providers.TurnRequest, sink *managerSink) (providers.TurnResult, error) {
	retries := m.limitConfig().TurnRetries
	// undelivered are steered messages a failed try left behind; they went into the next prompt, which counts as received once the agent answers it.
	var undelivered []string
	var spent *protocol.SessionUsage
	attempt, total := 0, 0
	// said records that any try of the turn produced something.
	said := false
	for {
		sink.tryOutput.Store(false)
		sink.tryProgress.Store(false)
		res, err := prov.RunTurn(ctx, req, sink)
		output := sink.tryOutput.Load()
		if output || err == nil {
			undelivered = nil
		}
		missed := res.Undelivered
		undelivered = append(undelivered, missed...)
		res.Undelivered = undelivered
		said = said || output
		res.Usage = addTokens(res.Usage, spent)
		if sink.tryProgress.Load() {
			attempt = 0
		}
		if !output && ctx.Err() == nil && req.Resume != nil && lostSession(err) && m.startOver(la, sink, &req, said) {
			addMissed(&req, missed)
			// The worker must let go of the turn before it can start again.
			res.Settled()
			continue
		}
		if err == nil || ctx.Err() != nil || attempt >= retries || total >= retries*turnRetryTotal || !m.passingFailure(la, err) {
			return res, err
		}
		if attempt >= backupAfterRetries {
			if next := m.planBackup(la, req.TurnID, err); next != nil && !next.back {
				return res, err
			}
		}
		if res.Persistence != nil {
			req.Resume = res.Persistence
		}
		if output {
			if req.Resume == nil {
				// The agent has no conversation to go on with, and the prompt alone would do the work twice.
				return res, err
			}
			req.Prompt, req.Attachments = turnRetryPrompt, nil
		}
		addMissed(&req, missed)
		attempt++
		total++
		spent = res.Usage
		// The worker must let go of the turn before it can start again.
		res.Settled()
		res.Settle = nil
		if !m.waitToRetry(ctx, la, sink, req.Resume, attempt, retries, err) {
			return res, context.Canceled
		}
	}
}

// addMissed puts steered messages a try did not take behind the prompt of the next one.
func addMissed(req *providers.TurnRequest, missed []string) {
	if len(missed) > 0 {
		req.Prompt += "\n\n" + strings.Join(missed, "\n\n")
	}
}

// waitToRetry closes what the failed try left open, shows the wait in the timeline and sits it out. It returns false when the turn was stopped meanwhile.
func (m *Manager) waitToRetry(ctx context.Context, la *liveSession, sink *managerSink, handle *protocol.SessionPersistenceHandle, attempt, retries int, cause error) bool {
	sink.closeTry()
	m.settleOpenRows(sink.sessionID, sink.turnID)
	la.mu.Lock()
	if la.deleted || la.snap.ActiveTurnID != sink.turnID {
		la.mu.Unlock()
		return false
	}
	la.retrying = true
	// A daemon that ends during the wait continues the agent's conversation at its next start.
	la.snap.Persistence = handle
	if saved, err := m.store.SaveSession(la.snap); err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	defer func() {
		la.mu.Lock()
		la.retrying = false
		la.mu.Unlock()
		m.setActivity(la, sink.turnID, "")
	}()

	wait := m.retryWait(attempt)
	retry := protocol.TurnRetry{Attempt: attempt, Max: retries, WaitSeconds: int(wait / time.Second), Error: clip(sink.red.Redact(strings.TrimSpace(cause.Error())), turnRetryErrorLimit)}
	sink.notice(protocol.TimelineItem{Severity: "warning", Text: retry.Text(), Retry: &retry})
	m.setActivity(la, sink.turnID, protocol.ActivityWaiting)
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// addTokens adds the tokens of earlier tries to the usage of the last one. Everything else in it, such as the cost, is a running total of the agent already.
func addTokens(last, earlier *protocol.SessionUsage) *protocol.SessionUsage {
	switch {
	case earlier == nil:
		return last
	case last == nil:
		return earlier
	}
	u := *last
	u.InputTokens += earlier.InputTokens
	u.CachedInputTokens += earlier.CachedInputTokens
	u.OutputTokens += earlier.OutputTokens
	return &u
}

// closeTry ends the text and forgets the tool calls of a try that failed, so the next one starts rows of its own.
func (s *managerSink) closeTry() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushSecretBuffersLocked()
	s.passOnTextLocked(true)
	for _, t := range []*streamedText{&s.reasoningText, &s.assistantText} {
		if t.row == nil {
			continue
		}
		row := *t.row
		*t = streamedText{}
		if !row.Item.Streaming {
			continue
		}
		row.Item.Streaming = false
		_ = s.mgr.store.UpdateTimelineRow(row)
		s.mgr.invalidateTimelineView(s.sessionID)
		s.mgr.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: s.sessionID, TurnID: s.turnID, Row: &row, Timestamp: time.Now().UTC()})
	}
	clear(s.tools)
	clear(s.doing)
	if s.lingerTimer != nil {
		s.lingerTimer.Stop()
	}
}

// rowsOfLastTry returns the rows a turn has since its last retry. A worker replays only the try it ran, whose events must not take the rows of an earlier one.
func rowsOfLastTry(rows []protocol.TimelineRow) []protocol.TimelineRow {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Retry != nil {
			return rows[i+1:]
		}
	}
	return rows
}
