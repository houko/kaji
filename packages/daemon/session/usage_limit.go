//go:build !js

package session

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Account usage-limit recovery, ported from Cindy's usage-limit auto-continue (apps/desktop/src/main/goal-host/usageLimit.ts, apps/desktop/src/shared/usageLimitRecovery.ts) and T3 Code's UsageLimitRecoveryWorker: a turn that fails on the subscription's 5-hour or weekly window is labeled on the session, and when the reset time is known the daemon continues the turn at reset unless the user acted first.

// usageResumeGrace is how long after the reported reset the continuation fires, so it does not race the provider's own window rollover.
var usageResumeGrace = 30 * time.Second

// usageResumeContinuePrompt is sent to a limited turn that already produced output.
const usageResumeContinuePrompt = "Your account usage limit has reset. Continue where you left off."

// usageLimitState is the per-session usage-limit bookkeeping kept on liveSession and guarded by its mutex.
type usageLimitState struct {
	// output records that the running turn streamed a reply or a tool call, which decides between continuing and resending.
	output bool
	// windows are the account windows the running turn observed in its own stream.
	windows []protocol.UsageMetric
	// spend is what the running turn reported so far (see usage_record.go).
	spend turnSpend
	// timer fires the armed continuation.
	timer *time.Timer
	// waiters hear whether the armed continuation started a turn (true) or was dropped (false).
	waiters []chan bool
	// lastFired is the reset time of the last continuation that fired at reset; a failure reporting the same window does not arm again, which would loop.
	lastFired time.Time
}

// SetUsageWindows registers where the manager reads the account usage windows the daemon last fetched for a provider (the usage service cache).
func (m *Manager) SetUsageWindows(fn func(provider string) []protocol.UsageMetric) {
	m.mu.Lock()
	m.usageWindows = fn
	m.mu.Unlock()
}

// SetUsageLimitAutoResume registers the daemon setting that decides whether a newly limited turn continues at reset by default.
func (m *Manager) SetUsageLimitAutoResume(fn func() bool) {
	m.mu.Lock()
	m.autoResumeDefault = fn
	m.mu.Unlock()
}

// PendingResume reports the usage-limit continuation a session is waiting on, if one is armed.
func (m *Manager) PendingResume(sessionID string) (protocol.SessionUsageLimit, bool) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionUsageLimit{}, false
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	if !la.snap.UsageLimit.WaitingForReset() {
		return protocol.SessionUsageLimit{}, false
	}
	return *la.snap.UsageLimit, true
}

// WaitForResume blocks while the session waits for its usage limit to reset. It returns true once the continuation started a turn, and false when none is armed, it is canceled, or ctx ends.
func (m *Manager) WaitForResume(ctx context.Context, sessionID string) bool {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false
	}
	la.mu.Lock()
	if !la.snap.UsageLimit.WaitingForReset() {
		la.mu.Unlock()
		return false
	}
	ch := make(chan bool, 1)
	la.usage.waiters = append(la.usage.waiters, ch)
	la.mu.Unlock()
	select {
	case <-ctx.Done():
		return false
	case fired := <-ch:
		return fired
	}
}

// SetUsageLimit arms or cancels a session's continuation at reset, or continues it now. A RunID naming an earlier limited turn is refused, so a stale banner cannot act.
func (m *Manager) SetUsageLimit(req protocol.SessionUsageLimitSetRequest) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(req.SessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	la.mu.Lock()
	lim := la.snap.UsageLimit
	switch {
	case lim == nil:
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q is not stopped by a usage limit", req.SessionID)
	case req.RunID != "" && req.RunID != lim.RunID:
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("the usage limit of run %s is no longer current", req.RunID)
	case req.ResumeNow:
		runID := lim.RunID
		la.mu.Unlock()
		if err := m.resumeAfterUsageLimit(req.SessionID, runID, true); err != nil {
			return protocol.SessionSnapshot{}, err
		}
		snap, _ := m.Get(req.SessionID)
		return snap, nil
	case req.AutoResume == nil:
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	case *req.AutoResume && lim.ResetAt == nil:
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errors.New("the usage limit reported no reset time to resume at")
	}
	next := *lim
	next.AutoResume = *req.AutoResume
	la.snap.UsageLimit = &next
	if next.AutoResume {
		m.armUsageResumeLocked(la)
	} else {
		la.usage.settle(false)
	}
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(snap)
	return snap, nil
}

// rearmUsageResumes restarts the timers of continuations persisted before a daemon restart; a reset that passed while the daemon was down continues right away.
func (m *Manager) rearmUsageResumes() {
	for _, la := range m.sessions {
		la.mu.Lock()
		if la.snap.UsageLimit.WaitingForReset() && !la.snap.Archived {
			m.armUsageResumeLocked(la)
		}
		la.mu.Unlock()
	}
}

// armUsageResumeLocked schedules the continuation of la's current usage limit, at least the grace from now. Caller holds la.mu.
func (m *Manager) armUsageResumeLocked(la *liveSession) {
	m.lookAtUsageLimitLocked(la, max(untilUsageResume(la.snap.UsageLimit), usageResumeGrace))
}

// lookAtUsageLimitLocked continues the limited turn after delay when its time has come by then, and looks again otherwise. It looks at the clock at least every laterLook, since a timer stands still while the machine sleeps. Caller holds la.mu.
func (m *Manager) lookAtUsageLimitLocked(la *liveSession, delay time.Duration) {
	if la.usage.timer != nil {
		la.usage.timer.Stop()
	}
	sessionID, runID := la.snap.ID, la.snap.UsageLimit.RunID
	la.usage.timer = time.AfterFunc(min(delay, laterLook), func() {
		la.mu.Lock()
		lim := la.snap.UsageLimit
		if !lim.WaitingForReset() || lim.RunID != runID {
			la.mu.Unlock()
			return
		}
		if left := untilUsageResume(lim); left > 0 {
			m.lookAtUsageLimitLocked(la, left)
			la.mu.Unlock()
			return
		}
		la.mu.Unlock()
		_ = m.resumeAfterUsageLimit(sessionID, runID, false)
	})
}

// untilUsageResume is how long lim's continuation still waits by the wall clock, which goes on while the machine sleeps.
func untilUsageResume(lim *protocol.SessionUsageLimit) time.Duration {
	return lim.ResetAt.Sub(time.Now().Round(0)) + usageResumeGrace
}

// beginTurnUsageLocked resets the usage evidence for a starting turn and drops any limit of the previous one: the user sent, retried or the session woke by itself, so a continuation would act on a stale turn. Caller holds la.mu.
func (la *liveSession) beginTurnUsageLocked() {
	la.usage.output = false
	la.usage.windows = nil
	la.usage.spend = turnSpend{}
	la.snap.UsageLimit = nil
	la.usage.settle(false)
}

// cancelUsageResumeLocked keeps the limit label but stops waiting for the reset. Caller holds la.mu and saves the snapshot.
func (la *liveSession) cancelUsageResumeLocked() {
	if lim := la.snap.UsageLimit; lim != nil && lim.AutoResume {
		next := *lim
		next.AutoResume = false
		la.snap.UsageLimit = &next
	}
	la.usage.settle(false)
}

// cancelUsageResume stops a session's armed continuation, for a stop request that found no running turn.
func (m *Manager) cancelUsageResume(la *liveSession) {
	la.mu.Lock()
	if !la.snap.UsageLimit.WaitingForReset() {
		la.mu.Unlock()
		return
	}
	la.cancelUsageResumeLocked()
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
}

// settle stops the timer and tells waiters whether the continuation started a turn.
func (u *usageLimitState) settle(fired bool) {
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
	for _, ch := range u.waiters {
		ch <- fired
	}
	u.waiters = nil
}

// usageLimitInputs are the daemon hooks usage-limit classification reads. Fetch them before taking a session's lock: m.mu is always taken before la.mu.
type usageLimitInputs struct {
	windows    func(provider string) []protocol.UsageMetric
	autoResume func() bool
}

func (m *Manager) usageLimitInputs() usageLimitInputs {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return usageLimitInputs{windows: m.usageWindows, autoResume: m.autoResumeDefault}
}

// classifyLocked classifies a failed turn and returns the limit to record on the session, or nil when the failure is not a usage limit. Caller holds la.mu.
func (in usageLimitInputs) classifyLocked(la *liveSession, turnID string, turnErr error, now time.Time) *protocol.SessionUsageLimit {
	var windows []protocol.UsageMetric
	if in.windows != nil {
		windows = in.windows(la.snap.Provider)
	}
	resetAt, limited := classifyUsageLimit(turnErr, mergeUsageWindows(windows, la.usage.windows), now)
	if !limited {
		return nil
	}
	lim := &protocol.SessionUsageLimit{RunID: turnID, Mode: protocol.UsageResumeResend}
	if la.usage.output {
		lim.Mode = protocol.UsageResumeContinue
	}
	if resetAt.IsZero() {
		return lim
	}
	lim.ResetAt = &resetAt
	// A failure that reports the window the last continuation already waited for would schedule the same wait forever.
	lim.AutoResume = !resetAt.Equal(la.usage.lastFired) && (in.autoResume == nil || in.autoResume())
	return lim
}

// resumeAfterUsageLimit continues the limited turn runID: a "continue" prompt after a turn that produced output, its original prompt otherwise. The prompt is sent through the daemon-sourced path, so it shows as an activity row and not as a user message. now skips the armed check for "Resume now".
func (m *Manager) resumeAfterUsageLimit(sessionID, runID string, now bool) error {
	la, ok := m.lookup(sessionID)
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	mode := ""
	if lim := la.snap.UsageLimit; lim != nil && lim.RunID == runID {
		mode = lim.Mode
	}
	la.mu.Unlock()
	if mode == "" {
		return fmt.Errorf("the usage limit of run %s is no longer current", runID)
	}
	req := protocol.SendSessionMessageRequest{SessionID: sessionID, Text: usageResumeContinuePrompt}
	if mode == protocol.UsageResumeResend {
		if text, attachments, ok := m.turnPrompt(sessionID, runID); ok {
			req.Text, req.Attachments = text, attachments
		}
	}

	la.mu.Lock()
	lim := la.snap.UsageLimit
	switch {
	case lim == nil || lim.RunID != runID:
		la.mu.Unlock()
		return fmt.Errorf("the usage limit of run %s is no longer current", runID)
	case !now && !lim.WaitingForReset():
		la.mu.Unlock()
		return nil
	case la.deleted || la.snap.Archived:
		la.mu.Unlock()
		return fmt.Errorf("session %q is archived", sessionID)
	case la.snap.Status == protocol.SessionStatusRunning || la.snap.Status == protocol.SessionStatusInitializing || la.snap.Status == protocol.SessionStatusClosed:
		la.mu.Unlock()
		return fmt.Errorf("session %q is not waiting for its usage limit", sessionID)
	}
	if lim.ResetAt != nil && !now {
		// Only a continuation that waited for the reset proves the window should have recovered; "Resume now" before it may hit the same window again, which still resets in the future.
		la.usage.lastFired = *lim.ResetAt
	}
	la.snap.UsageLimit = nil
	if la.usage.timer != nil {
		la.usage.timer.Stop()
		la.usage.timer = nil
	}
	waiters := la.usage.waiters
	la.usage.waiters = nil
	la.mu.Unlock()

	_, err := m.sendMessage(req, &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindUsageResume, SessionID: sessionID})
	for _, ch := range waiters {
		ch <- err == nil
	}
	return err
}

// turnPrompt finds the prompt that started turn turnID: a user message, an earlier continuation, a goal turn's directive, or a message another session sent.
func (m *Manager) turnPrompt(sessionID, turnID string) (string, []protocol.SessionAttachment, bool) {
	rows, err := m.store.TurnRows(sessionID, turnID)
	if err != nil {
		return "", nil, false
	}
	for _, r := range rows {
		it := r.Item
		switch {
		case it.Type == protocol.TimelineUserMessage && !isSteerRow(it), it.Type == protocol.TimelineUsageResumed, it.Type == protocol.TimelineGoalTurn:
			return it.Text, it.Attachments, true
		case it.Type == protocol.TimelineToolCall && strings.HasPrefix(it.CallID, "kaji-session-message:") && it.Detail != nil:
			return it.Detail.Output, it.Attachments, true
		}
	}
	return "", nil, false
}

// usageResumedItem is the activity row recorded for a continuation the daemon sent after a usage limit reset.
func usageResumedItem(item protocol.TimelineItem) protocol.TimelineItem {
	item.Type = protocol.TimelineUsageResumed
	return item
}

// markOutput records that the turn produced something the model would have to redo.
func (s *managerSink) markOutput() {
	s.tryOutput.Store(true)
	if s.outputMarked.Load() || !s.outputMarked.CompareAndSwap(false, true) {
		return
	}
	s.la.mu.Lock()
	s.la.usage.output = true
	s.la.mu.Unlock()
}

// observeUsageWindows keeps the latest value of each account window the turn observed.
func (s *managerSink) observeUsageWindows(windows []protocol.UsageMetric) {
	if len(windows) == 0 {
		return
	}
	s.la.mu.Lock()
	s.la.usage.windows = mergeUsageWindows(s.la.usage.windows, windows)
	s.la.mu.Unlock()
}

// mergeUsageWindows overlays newer windows onto base by window ID.
func mergeUsageWindows(base, newer []protocol.UsageMetric) []protocol.UsageMetric {
	if len(newer) == 0 {
		return base
	}
	out := append([]protocol.UsageMetric(nil), base...)
	for _, w := range newer {
		replaced := false
		for i := range out {
			if w.ID != "" && out[i].ID == w.ID {
				out[i] = w
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, w)
		}
	}
	return out
}

// ---- classification ----

// asciiLowerFold returns ASCII uppercase folded to lowercase.
func asciiLowerFold(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// indexFoldASCII finds the first index of lower (must be all lowercase ASCII) in s, case-insensitively on ASCII bytes.
func indexFoldASCII(s, lower string) int {
	n := len(lower)
	if n == 0 {
		return 0
	}
	if len(s) < n {
		return -1
	}
	first := lower[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		if asciiLowerFold(s[i]) == first {
			matched := true
			for j := 1; j < n; j++ {
				if asciiLowerFold(s[i+j]) != lower[j] {
					matched = false
					break
				}
			}
			if matched {
				return i
			}
		}
	}
	return -1
}

func containsFoldASCII(s, lower string) bool {
	return indexFoldASCII(s, lower) >= 0
}

func hasPrefixFoldASCII(s, lower string) bool {
	if len(s) < len(lower) {
		return false
	}
	for i := 0; i < len(lower); i++ {
		if asciiLowerFold(s[i]) != lower[i] {
			return false
		}
	}
	return true
}

// isBillingDepletionText matches (?i)insufficient_quota|billing_error|exceeded your current quota|credit balance (?:is )?too low|credits? (?:depleted|exhausted)|out of credits
func isBillingDepletionText(s string) bool {
	if containsFoldASCII(s, "insufficient_quota") ||
		containsFoldASCII(s, "billing_error") ||
		containsFoldASCII(s, "exceeded your current quota") ||
		containsFoldASCII(s, "out of credits") {
		return true
	}
	for off := 0; off < len(s); {
		i := indexFoldASCII(s[off:], "credit")
		if i < 0 {
			break
		}
		rest := s[off+i+len("credit"):]
		if hasPrefixFoldASCII(rest, " balance too low") || hasPrefixFoldASCII(rest, " balance is too low") {
			return true
		}
		if len(rest) > 0 && (rest[0] == 's' || rest[0] == 'S') {
			rest = rest[1:]
		}
		if hasPrefixFoldASCII(rest, " depleted") || hasPrefixFoldASCII(rest, " exhausted") {
			return true
		}
		off += i + len("credit")
	}
	return false
}

// isUsageLimitText matches (?i)you(?:'|’)ve hit your (?:(?:session|weekly|5[- ]hour|usage) )?limit|usage[ _-]?limit|usagelimitexceeded|rate[ _-]?limit|too many requests
func isUsageLimitText(s string) bool {
	if containsFoldASCII(s, "too many requests") || containsFoldASCII(s, "usagelimitexceeded") {
		return true
	}
	for off := 0; off < len(s); {
		i := indexFoldASCII(s[off:], "limit")
		if i < 0 {
			break
		}
		pos := off + i
		// Check "usage[ _-]?limit" and "rate[ _-]?limit" directly before "limit".
		if pos >= 5 && hasPrefixFoldASCII(s[pos-5:], "usage") {
			return true
		}
		if pos >= 6 && (s[pos-1] == ' ' || s[pos-1] == '_' || s[pos-1] == '-') && hasPrefixFoldASCII(s[pos-6:], "usage") {
			return true
		}
		if pos >= 4 && hasPrefixFoldASCII(s[pos-4:], "rate") {
			return true
		}
		if pos >= 5 && (s[pos-1] == ' ' || s[pos-1] == '_' || s[pos-1] == '-') && hasPrefixFoldASCII(s[pos-5:], "rate") {
			return true
		}
		// Check "you(?:'|’)ve hit your (?:(?:session|weekly|5[- ]hour|usage) )?limit".
		before := s[:pos]
		if len(before) > 0 && before[len(before)-1] == ' ' {
			b2 := before[:len(before)-1]
			// Strip optional qualifier ("session", "weekly", "5-hour", "5 hour", "usage") followed by space.
			if len(b2) >= 7 && hasPrefixFoldASCII(b2[len(b2)-7:], "session") {
				b2 = b2[:len(b2)-7]
			} else if len(b2) >= 6 && hasPrefixFoldASCII(b2[len(b2)-6:], "weekly") {
				b2 = b2[:len(b2)-6]
			} else if len(b2) >= 6 && (b2[len(b2)-5] == '-' || b2[len(b2)-5] == ' ') && b2[len(b2)-6] == '5' && hasPrefixFoldASCII(b2[len(b2)-4:], "hour") {
				b2 = b2[:len(b2)-6]
			} else if len(b2) >= 5 && hasPrefixFoldASCII(b2[len(b2)-5:], "usage") {
				b2 = b2[:len(b2)-5]
			}
			if len(b2) > 0 && b2[len(b2)-1] == ' ' {
				b2 = b2[:len(b2)-1]
			} else {
				// No qualifier matched, restore before[:len-1]
				b2 = before[:len(before)-1]
			}
			if len(b2) >= len("you've hit your") && hasPrefixFoldASCII(b2[len(b2)-len("ve hit your"):], "ve hit your") {
				prefix := b2[:len(b2)-len("ve hit your")]
				if strings.HasSuffix(prefix, "'") && len(prefix) >= 4 && hasPrefixFoldASCII(prefix[len(prefix)-4:], "you'") {
					return true
				}
				if strings.HasSuffix(prefix, "\u2019") && len(prefix) >= 3+len("\u2019") && hasPrefixFoldASCII(prefix[len(prefix)-3-len("\u2019"):], "you\u2019") {
					return true
				}
			}
		}
		off = pos + len("limit")
	}
	return false
}

// isAccountLimitText matches (?i)usage[ _-]?limit|hit your
func isAccountLimitText(s string) bool {
	if containsFoldASCII(s, "hit your") {
		return true
	}
	for off := 0; off < len(s); {
		i := indexFoldASCII(s[off:], "usage")
		if i < 0 {
			break
		}
		rest := s[off+i+len("usage"):]
		if len(rest) > 0 && (rest[0] == ' ' || rest[0] == '_' || rest[0] == '-') {
			rest = rest[1:]
		}
		if hasPrefixFoldASCII(rest, "limit") {
			return true
		}
		off += i + len("usage")
	}
	return false
}

var (
	isoTimeText      = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:\d{2})`)
	labeledEpochText = regexp.MustCompile(`(?i)(?:reset(?:s|_at|At)?|retry[_\s-]*after)\D{0,12}(\d{10,13})\b`)
	// relativeResetText reads "try again in ~5 min", "resets in 2h 10m", "try again in 4 days 23 hours 59 minutes" and "retry after 30 seconds".
	relativeResetText = regexp.MustCompile(`(?i)(?:resets?|retry(?:\s+after)?|try\s+again)\s+(?:in\s+)?(?:~\s*|about\s+)?(?:(\d+)\s*d(?:ays?)?[\s,]*)?(?:(\d+)\s*h(?:ours?|rs?)?[\s,]*)?(?:(\d+)\s*m(?:in(?:ute)?s?)?[\s,]*)?(?:(\d+)\s*s(?:ec(?:ond)?s?)?)?`)
	// clockResetText reads Claude's "resets 1:20am (Pacific/Auckland)" and Codex's "try again at 3:05 PM" or "try again at Oct 8th, 2026 3:05 PM"; without a zone the daemon's local time applies, since the CLI runs on the daemon's machine.
	clockResetText = regexp.MustCompile(`(?i)\b(?:resets?(?:\s+at)?|try\s+again\s+at)\s+(?:([a-z]{3})[a-z]*\.?\s+(\d{1,2})(?:st|nd|rd|th)?,\s*(\d{4})\s+(?:at\s+)?)?(\d{1,2})(?::(\d{2}))?\s*(am|pm)\b(?:\s*\(([^)]+)\))?`)
)

var monthIndex = map[string]time.Month{
	"jan": time.January, "feb": time.February, "mar": time.March, "apr": time.April, "may": time.May, "jun": time.June,
	"jul": time.July, "aug": time.August, "sep": time.September, "oct": time.October, "nov": time.November, "dec": time.December,
}

// classifyUsageLimit reports whether a turn failure is an account usage limit and, when a reliable time is known, when it resets. The time comes, in order, from the structured reset the provider attached to the error, from the account's exhausted windows (the latest of them, so every limited window has recovered), and from the error text. A reset already in the past is no reliable time: the provider is repeating a window that should have recovered.
func classifyUsageLimit(err error, windows []protocol.UsageMetric, now time.Time) (time.Time, bool) {
	if err == nil {
		return time.Time{}, false
	}
	text := err.Error()
	var limitErr *providers.UsageLimitError
	structured := errors.As(err, &limitErr)
	if !structured && (isBillingDepletionText(text) || !isUsageLimitText(text)) {
		return time.Time{}, false
	}
	if structured && !limitErr.ResetAt.IsZero() {
		if limitErr.ResetAt.After(now) {
			return limitErr.ResetAt.UTC(), true
		}
		return time.Time{}, true
	}
	if at := exhaustedWindowsReset(windows, now); !at.IsZero() {
		return at, true
	}
	return parseResetText(text, now), true
}

// exhaustedWindowsReset is the latest future reset among windows that are used up.
func exhaustedWindowsReset(windows []protocol.UsageMetric, now time.Time) time.Time {
	var latest time.Time
	for _, w := range windows {
		if w.UsedPercent < 100 || w.ResetAt == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, w.ResetAt)
		if err != nil || !at.After(now) {
			continue
		}
		if at.After(latest) {
			latest = at.UTC()
		}
	}
	return latest
}

// parseResetText finds a future reset time in an error message, or returns zero.
func parseResetText(text string, now time.Time) time.Time {
	// Quick scan for digits, 'T', and 10+ digit runs to skip regexes that cannot match.
	hasDigit := false
	hasT := false
	hasColon := false
	maxDigitRun := 0
	curDigits := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c >= '0' && c <= '9' {
			hasDigit = true
			curDigits++
			if curDigits > maxDigitRun {
				maxDigitRun = curDigits
			}
		} else {
			curDigits = 0
			if c == 'T' {
				hasT = true
			} else if c == ':' {
				hasColon = true
			}
		}
	}
	if !hasDigit {
		return time.Time{}
	}
	if hasT && hasColon && maxDigitRun >= 4 {
		for _, s := range isoTimeText.FindAllString(text, -1) {
			for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00"} {
				if at, err := time.Parse(layout, s); err == nil && at.After(now) {
					return at.UTC()
				}
			}
		}
	}
	if maxDigitRun >= 10 {
		if m := labeledEpochText.FindStringSubmatch(text); m != nil {
			if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				if n >= 100_000_000_000 {
					n /= 1000
				}
				if at := time.Unix(n, 0).UTC(); at.After(now) {
					return at
				}
			}
		}
	}
	hasCue := containsFoldASCII(text, "reset") || containsFoldASCII(text, "retry") || containsFoldASCII(text, "try")
	if !hasCue {
		return time.Time{}
	}
	for _, m := range relativeResetText.FindAllStringSubmatch(text, -1) {
		var d time.Duration
		for i, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second} {
			if m[i+1] == "" {
				continue
			}
			n, _ := strconv.Atoi(m[i+1])
			d += time.Duration(n) * unit
		}
		if d > 0 {
			return now.Add(d).UTC()
		}
	}
	if containsFoldASCII(text, "am") || containsFoldASCII(text, "pm") {
		return parseClockReset(text, now)
	}
	return time.Time{}
}

// parseClockReset reads a wall-clock reset ("resets 1:20am (Europe/Paris)", "try again at 3:05 PM"); a time of day already past today means tomorrow.
func parseClockReset(text string, now time.Time) time.Time {
	m := clockResetText.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}
	}
	hour, _ := strconv.Atoi(m[4])
	minute := 0
	if m[5] != "" {
		minute, _ = strconv.Atoi(m[5])
	}
	if hour < 1 || hour > 12 || minute > 59 {
		return time.Time{}
	}
	hour %= 12
	if strings.EqualFold(m[6], "pm") {
		hour += 12
	}
	loc := now.Location()
	if zone := strings.TrimSpace(m[7]); zone != "" {
		l, err := time.LoadLocation(zone)
		if err != nil {
			return time.Time{}
		}
		loc = l
	}
	if m[1] != "" {
		month, ok := monthIndex[strings.ToLower(m[1])]
		day, _ := strconv.Atoi(m[2])
		year, _ := strconv.Atoi(m[3])
		if !ok || day < 1 || day > 31 {
			return time.Time{}
		}
		if at := time.Date(year, month, day, hour, minute, 0, 0, loc); at.After(now) {
			return at.UTC()
		}
		return time.Time{}
	}
	local := now.In(loc)
	at := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
	if !at.After(now) {
		at = at.AddDate(0, 0, 1)
	}
	return at.UTC()
}
