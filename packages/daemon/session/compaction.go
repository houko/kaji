//go:build !js

package session

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Native context compaction, after Alma's and Amp's context compaction: /compact asks the provider to shrink its own session context, and the daemon compacts by itself once a finished turn filled the context window past the auto-compact threshold, or once a turn failed because the window overflowed, in which case the failed prompt is sent again ("compact then continue"). A compaction runs in the session's turn slot, so prompts sent meanwhile queue behind it, and it is recorded as a TimelineCompaction row.

// compactCommand is the text a queued compaction shows; the instructions follow the command.
const compactCommand = "/compact"

// compactTurnPrefix starts the turn ID of a compaction running in the session's turn slot.
const compactTurnPrefix = "compact-"

// compactionState is the per-session compaction bookkeeping kept on liveSession and guarded by its mutex.
type compactionState struct {
	// retryTurnID is the first turn after a compaction that answered a context window overflow, such as the resent prompt or the goal's next turn; overflowing again surfaces the error instead of compacting once more.
	retryTurnID string
	// resendPending marks that an overflow compaction was queued, so the next turn that starts becomes retryTurnID.
	resendPending bool
	// finishedLast marks that a manual compaction succeeded after the last turn, so the session's latest work is the compaction.
	finishedLast bool
	// settles is the turn that ended with this compaction to follow, nil once another turn starts. If the compaction is the last of it, its end reports the turn once more, as settled.
	settles *TurnSettled
}

// SetAutoCompactDefault registers where the manager reads the daemon's auto-compact setting.
func (m *Manager) SetAutoCompactDefault(fn func() protocol.AutoCompactConfig) {
	m.mu.Lock()
	m.autoCompactDefault = fn
	m.mu.Unlock()
}

// compactionInputs are the daemon setting and provider registry compaction decisions read. Fetch them before taking a session's lock: m.mu is always taken before la.mu.
type compactionInputs struct {
	def      protocol.AutoCompactConfig
	registry *providers.Registry
}

func (m *Manager) compactionInputs() compactionInputs {
	m.mu.RLock()
	in := compactionInputs{registry: m.registry}
	def := m.autoCompactDefault
	m.mu.RUnlock()
	if def != nil {
		in.def = def()
	}
	return in
}

// supports reports whether provider can compact its session natively.
func (in compactionInputs) supports(provider string) bool {
	if in.registry == nil {
		return false
	}
	prov, ok := in.registry.Get(provider)
	if !ok {
		return false
	}
	_, ok = prov.(providers.Compactor)
	return ok && prov.Capabilities().SupportsCompaction
}

// autoCompactLocked reports whether the turn that just completed left the context window at or past the session's auto-compact threshold, so the daemon compacts before the next queued prompt or goal turn runs. It never compacts while the session waits on a permission or a question, or when a compaction is already next. Caller holds la.mu.
func (in compactionInputs) autoCompactLocked(la *liveSession) bool {
	s := la.snap
	if la.rewinding || len(s.PendingPermissions) > 0 || len(s.PendingQuestions) > 0 || s.Persistence == nil {
		return false
	}
	if len(s.QueuedMessages) > 0 && isCompactionSource(s.QueuedMessages[0].Source) {
		return false
	}
	on, threshold := protocol.ResolveAutoCompact(in.def, s.AutoCompact)
	if !on || s.Usage.ContextFraction()*100 < float64(threshold) {
		return false
	}
	return in.supports(s.Provider)
}

// queueOverflowCompactionLocked queues a compaction and then the prompt of turn turnID again when the turn failed because the context window overflowed, the provider can compact, and the turn was not itself such a retry. A goal turn gets no resend: the goal sends its next turn once the compaction is done. Caller holds la.mu and has applied the turn's persistence handle.
func (m *Manager) queueOverflowCompactionLocked(la *liveSession, in compactionInputs, turnID string, turnErr error) bool {
	if !isContextWindowExceeded(turnErr) || la.rewinding || la.snap.Persistence == nil || la.compact.retryTurnID == turnID || !in.supports(la.snap.Provider) {
		return false
	}
	var retry *protocol.QueuedMessage
	if g := la.snap.Goal; g == nil || g.RunID != turnID {
		text, attachments, ok := m.turnPrompt(la.snap.ID, turnID)
		if !ok {
			return false
		}
		retry = &protocol.QueuedMessage{
			ID:          "q-" + uuid.NewString()[:8],
			Text:        text,
			Attachments: attachments,
			CreatedAt:   time.Now().UTC(),
			Source:      &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindCompactRetry, SessionID: la.snap.ID},
		}
	}
	queue := la.snap.QueuedMessages
	head := []protocol.QueuedMessage{compactionQueued(la.snap.ID, protocol.CompactionOverflow, in.def.Instructions)}
	if len(queue) > 0 && isCompactionSource(queue[0].Source) {
		// A compaction someone already asked for runs as the overflow's compaction.
		head, queue = queue[:1], queue[1:]
	}
	if retry != nil {
		head = append(head, *retry)
	}
	la.snap.QueuedMessages = append(append([]protocol.QueuedMessage(nil), head...), queue...)
	la.compact.resendPending = true
	return true
}

// Compact compacts a session's provider context, right away when it is idle and right after its running turn otherwise. A provider that cannot compact natively changes nothing and reports Unsupported; Handoff instead starts a fresh provider session seeded with the conversation's chat history.
func (m *Manager) Compact(req protocol.SessionCompactRequest) (protocol.SessionCompactResponse, error) {
	la, ok := m.lookup(req.SessionID)
	if !ok {
		return protocol.SessionCompactResponse{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	if req.Handoff {
		snap, err := m.startFreshWithHandoff(la, req.SessionID)
		return protocol.SessionCompactResponse{Session: snap}, err
	}
	in := m.compactionInputs()
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	if !in.supports(snap.Provider) {
		return protocol.SessionCompactResponse{Session: snap, Unsupported: true}, nil
	}
	idle := snap.Status != protocol.SessionStatusRunning && snap.Status != protocol.SessionStatusInitializing
	if idle && snap.Persistence == nil {
		return protocol.SessionCompactResponse{}, errors.New("there is nothing to compact yet: the session has no provider session")
	}
	out, err := m.sendMessage(protocol.SendSessionMessageRequest{SessionID: req.SessionID, Text: compactText(req.Instructions)}, &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindCompaction, SessionID: req.SessionID, Event: protocol.CompactionManual})
	return protocol.SessionCompactResponse{Session: out}, err
}

// SetSessionAutoCompact sets or clears a session's auto-compact override.
func (m *Manager) SetSessionAutoCompact(req protocol.SessionAutoCompactSetRequest) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(req.SessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	var setting *protocol.AutoCompactSetting
	if req.Setting != nil {
		if err := protocol.ValidateAutoCompactThreshold(req.Setting.ThresholdPercent); err != nil {
			return protocol.SessionSnapshot{}, err
		}
		cp := *req.Setting
		setting = &cp
	}
	la.mu.Lock()
	la.snap.AutoCompact = setting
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

// startFreshWithHandoff drops an idle session's provider session and seeds its next turn with the conversation's chat history, for a provider that cannot compact natively.
func (m *Manager) startFreshWithHandoff(la *liveSession, sessionID string) (protocol.SessionSnapshot, error) {
	snap, _ := m.Get(sessionID)
	rows, err := m.activeTimeline(snap.ID)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	budget := m.handoffBudgetTokens(snap.Provider, snap.Model)
	handoff := chatHistoryHandoff(snap.ID, budget, rows, chatHistoryCompacted, 0, "", "")
	if handoff == "" {
		return protocol.SessionSnapshot{}, errors.New("there is no conversation to hand off yet")
	}
	la.mu.Lock()
	switch {
	case la.rewinding || la.snap.Status == protocol.SessionStatusRunning || la.snap.Status == protocol.SessionStatusInitializing:
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errors.New("the session is working; start fresh once its turn ends")
	case la.snap.Status == protocol.SessionStatusClosed:
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errors.New("session is closed")
	}
	if err := movePromptErrLocked(la); err != nil {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, err
	}
	la.snap.Persistence = nil
	m.setPendingHandoffLocked(la, handoff)
	before := 0
	if la.snap.Usage != nil {
		before = la.snap.Usage.ContextWindowUsed
	}
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	row, err := m.store.AppendTimelineRow(saved.ID, saved.Epoch, protocol.TimelineItem{
		Type:       protocol.TimelineCompaction,
		ID:         "cmp-" + uuid.NewString()[:8],
		Compaction: &protocol.CompactionDetail{Trigger: protocol.CompactionHandoff, BeforeTokens: before},
	})
	if err == nil {
		saved = m.noteCompactionRow(la, row)
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// startCompactionLocked starts the compaction a dispatched /compact asked for in the session's turn slot. Caller holds la.mu, which it releases.
func (m *Manager) startCompactionLocked(la *liveSession, text, trigger string) (protocol.SessionSnapshot, error) {
	if trigger == "" {
		trigger = protocol.CompactionManual
	}
	instructions := compactInstructions(text)
	turnID := compactTurnPrefix + uuid.NewString()[:8]
	la.beginTurnUsageLocked()
	la.snap.Status = protocol.SessionStatusRunning
	la.snap.ActiveTurnID = turnID
	la.snap.WaitingOn = nil
	la.snap.TurnStartedAt = new(time.Now().UTC())
	la.snap.LastError = ""
	if trigger == protocol.CompactionManual {
		la.snap.AttentionRequired = false
		la.snap.AttentionReason = ""
		la.snap.AttentionTimestamp = nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	la.cancelTurn = cancel
	before := 0
	if la.snap.Usage != nil {
		before = la.snap.Usage.ContextWindowUsed
	}
	snap := la.snap
	la.mu.Unlock()

	row, err := m.store.AppendTimelineRow(snap.ID, snap.Epoch, protocol.TimelineItem{
		Type:       protocol.TimelineCompaction,
		ID:         "cmp-" + uuid.NewString()[:8],
		TurnID:     turnID,
		Streaming:  true,
		Compaction: &protocol.CompactionDetail{Trigger: trigger, Instructions: instructions, BeforeTokens: before},
	})
	if err == nil {
		snap = m.noteCompactionRow(la, row)
	}
	m.broadcastUpdate(snap)
	m.watchCompaction(la, snap.ID, turnID, row, time.Now())
	go m.executeCompaction(ctx, la, turnID, row)
	return snap, nil
}

// noteCompactionRow records a compaction row as the session's latest and streams it.
func (m *Manager) noteCompactionRow(la *liveSession, row protocol.TimelineRow) protocol.SessionSnapshot {
	la.mu.Lock()
	if row.Sequence > la.snap.LastSequence {
		la.snap.LastSequence = row.Sequence
	}
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	m.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: snap.ID, TurnID: row.Item.TurnID, Row: &row, Timestamp: row.Timestamp})
	return snap
}

// executeCompaction asks the session's provider to compact its session and settles the compaction.
func (m *Manager) executeCompaction(ctx context.Context, la *liveSession, turnID string, row protocol.TimelineRow) {
	la.mu.Lock()
	snap := la.snap
	sysPrompt := la.systemPrompt
	sessionEnv := la.env
	la.mu.Unlock()
	startedAt := time.Now()

	prov, ok := m.getRegistry().Get(snap.Provider)
	if !ok {
		m.finishCompaction(la, turnID, row, startedAt, nil, fmt.Errorf("provider %q unavailable", snap.Provider))
		return
	}
	compactor, ok := prov.(providers.Compactor)
	if !ok {
		m.finishCompaction(la, turnID, row, startedAt, nil, providers.ErrCompactionUnsupported)
		return
	}
	sink := m.newSink(la, snap, turnID)
	req := providers.CompactRequest{TurnRequest: m.turnRequest(la, snap, sysPrompt, sessionEnv, turnID, sink), Instructions: row.Item.Compaction.Instructions}
	launch, err := m.openLaunch(ctx, la, snap, prov)
	if err != nil {
		m.finishCompaction(la, turnID, row, startedAt, nil, err)
		return
	}
	applyOpenLaunch(&req.TurnRequest, launch)
	res, err := compactor.Compact(ctx, req, sink)
	m.endCompaction(la, snap, sink, row, startedAt, res, err)
}

// endCompaction settles a compaction its provider returned from.
func (m *Manager) endCompaction(la *liveSession, snap protocol.SessionSnapshot, sink *managerSink, row protocol.TimelineRow, startedAt time.Time, res providers.TurnResult, err error) {
	if errors.Is(err, providers.ErrTurnDetached) {
		sink.leave()
		m.leaveTurn(snap.ID, sink.turnID)
		return
	}
	sink.finalize(time.Since(startedAt).Milliseconds(), snap.Model, nil)
	m.finishCompaction(la, sink.turnID, row, startedAt, &res, err)
	res.Settled()
}

// finishCompaction settles compaction turnID: it records the tokens before and after on its row, counts a success, and hands the session to whatever waits next: the queued prompt (such as one resent after an overflow) or the goal's next turn.
func (m *Manager) finishCompaction(la *liveSession, turnID string, row protocol.TimelineRow, startedAt time.Time, res *providers.TurnResult, compactErr error) {
	// A compaction the stall watchdog stopped failed; its provider only reports the interrupt.
	compactErr = turnErrAfterStall(la, turnID, compactErr)
	waits := m.turnWaits(la, compactErr)
	la.mu.Lock()
	if la.snap.ActiveTurnID != turnID {
		la.mu.Unlock()
		return
	}
	m.recordUsageLocked(la, turnID, res)
	la.cancelTurn = nil
	la.snap.ActiveTurnID = ""
	la.snap.TurnStartedAt = nil
	la.snap.Activity = ""
	la.snap.PendingPermissions = nil
	la.snap.PendingQuestions = nil
	detail := *row.Item.Compaction
	detail.DurationMs = max(time.Since(startedAt).Milliseconds(), 1)
	var usage *protocol.SessionUsage
	if res != nil {
		if res.Persistence != nil {
			la.snap.Persistence = res.Persistence
		}
		if c := res.Compaction; c != nil {
			if c.BeforeTokens > 0 {
				detail.BeforeTokens = c.BeforeTokens
			}
			detail.AfterTokens = c.AfterTokens
		}
		usage = res.Usage
	}
	if m.leaveLostSessionLocked(la, compactErr) {
		// Starting over with the chat history leaves the context as short as a compaction would have.
		compactErr = nil
		detail.Trigger, detail.SessionLost = protocol.CompactionHandoff, true
	}
	var next *protocol.QueuedMessage
	canceled := errors.Is(compactErr, context.Canceled)
	switch {
	case canceled:
		la.snap.Status = protocol.SessionStatusIdle
		detail.Canceled = true
		if la.compact.resendPending {
			// The overflowed turn was handed over to this compaction, so stopping it stops that turn's prompt.
			la.lastTurnCanceled = true
		}
		dropCompactRetryLocked(la)
		if la.dispatchAfterCancel && !la.rewinding && len(la.snap.QueuedMessages) > 0 {
			next = new(la.takeQueuedLocked())
		}
	case compactErr != nil:
		la.snap.Status = protocol.SessionStatusError
		reason := m.redactorFor(la.snap.WorkspaceID).Redact(compactErr.Error())
		la.snap.LastError = reason
		if detail.Trigger == protocol.CompactionOverflow {
			la.snap.LastError = "The context window overflowed and compacting it failed: " + reason
		}
		detail.Error = reason
		dropCompactRetryLocked(la)
	default:
		la.snap.Status = protocol.SessionStatusIdle
		la.snap.LastError = ""
		la.snap.CompactionCount++
		la.compact.finishedLast = detail.Trigger == protocol.CompactionManual
		if usage != nil && usage.ContextWindowUsed > 0 && detail.AfterTokens == 0 {
			detail.AfterTokens = usage.ContextWindowUsed
		}
		la.snap.Usage = compactedUsage(la.snap.Usage, usage, detail.AfterTokens)
		switch {
		case la.rewinding || len(la.snap.QueuedMessages) == 0:
		case la.reattaching:
			la.reattachHeld = true
		default:
			next = new(la.takeQueuedLocked())
		}
	}
	la.dispatchAfterCancel = false
	failed := compactErr != nil && !canceled
	goalNext := next == nil && !failed && la.goalTurnReadyLocked()
	if next != nil || goalNext {
		waits = turnWait{}
	}
	m.startWaitLocked(la, waits)
	attention := settleAttention(&la.snap, failed, next != nil || goalNext || waits.on != nil, time.Now().UTC())
	saved, _ := m.store.SaveSession(la.snap)
	la.snap = saved
	waiters := la.finishChans
	la.finishChans = nil
	followers := m.subsForChild(saved.ID)
	settles := la.compact.settles
	la.compact.settles = nil
	handedOver := func() {}
	if next != nil {
		handedOver = la.beginHandoverLocked()
	}
	la.mu.Unlock()
	m.settleTurnWatch(saved.ID, turnID)

	row.Item.Streaming = false
	row.Item.Compaction = &detail
	if err := m.store.UpdateTimelineRow(row); err == nil {
		m.invalidateTimelineView(saved.ID)
		m.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: saved.ID, TurnID: turnID, Row: &row, Timestamp: time.Now().UTC()})
	}
	m.broadcastUpdate(saved)
	if attention != "" {
		m.broadcastAttention(AttentionSignal{Session: saved, Reason: attention, UnreadSince: saved.AttentionTimestamp})
	}
	for _, ch := range waiters {
		close(ch)
	}
	m.notifyFinishSettled(saved, followers, turnID, compactErr, next != nil || goalNext)
	if settles != nil && next == nil && !goalNext {
		ev := *settles
		ev.Session, ev.Continues = saved, false
		if detail.Trigger == protocol.CompactionOverflow {
			// The prompt of the turn was to run again after the compaction, so nothing answered it.
			ev.Failed, ev.Canceled = failed, canceled
		}
		m.broadcastTurnSettled(ev)
	}

	switch {
	case next != nil:
		_, _ = m.deliverPrompt(protocol.SendSessionMessageRequest{
			SessionID:        saved.ID,
			Text:             next.Text,
			Attachments:      next.Attachments,
			TurnStallMinutes: next.TurnStallMinutes,
			Spoken:           next.Spoken,
		}, next.ClientMessageID, next.Source, true)
		handedOver()
	case goalNext:
		m.continueGoal(saved.ID)
	}
}

// resending reports whether the prompt of a turn that overflowed the context window is still to be answered: it waits behind its compaction or runs again now.
func (c compactionState) resending(activeTurnID string) bool {
	return c.resendPending || c.retryTurnID != "" && c.retryTurnID == activeTurnID
}

// compactedUsage is the session's usage after a compaction: the provider's report when it has the context window, otherwise the previous usage with the tokens the context holds now.
func compactedUsage(prev, reported *protocol.SessionUsage, after int) *protocol.SessionUsage {
	if reported != nil && reported.ContextWindowMaxTokens > 0 {
		u := *reported
		return &u
	}
	if prev == nil || after <= 0 {
		return prev
	}
	u := *prev
	u.ContextWindowUsed = after
	return &u
}

// dropCompactRetryLocked removes the prompt queued to run again after a compaction that did not happen; the overflow it answers stays the turn's outcome. Caller holds la.mu.
func dropCompactRetryLocked(la *liveSession) {
	la.compact.resendPending = false
	// A message sent to interrupt the compaction waits ahead of it.
	la.snap.QueuedMessages = slices.DeleteFunc(slices.Clone(la.snap.QueuedMessages), func(q protocol.QueuedMessage) bool {
		return q.Source != nil && q.Source.Kind == protocol.SessionMessageKindCompactRetry
	})
}

// compactionQueued is a compaction the daemon queues by itself, for trigger CompactionAuto or CompactionOverflow.
func compactionQueued(sessionID, trigger, instructions string) protocol.QueuedMessage {
	return protocol.QueuedMessage{
		ID:        "q-" + uuid.NewString()[:8],
		Text:      compactText(instructions),
		CreatedAt: time.Now().UTC(),
		Source:    &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindCompaction, SessionID: sessionID, Event: trigger},
	}
}

// isCompactionSource reports whether a message source marks a queued compaction.
func isCompactionSource(src *protocol.SessionMessageSource) bool {
	return src != nil && src.Kind == protocol.SessionMessageKindCompaction
}

// compactText is the /compact command with optional instructions.
func compactText(instructions string) string {
	if instructions = strings.TrimSpace(instructions); instructions != "" {
		return compactCommand + " " + instructions
	}
	return compactCommand
}

// compactInstructions reads the instructions back from a queued compaction's text, which the queue editor may have changed.
func compactInstructions(text string) string {
	text = strings.TrimSpace(text)
	if rest, ok := strings.CutPrefix(text, compactCommand); ok {
		return strings.TrimSpace(rest)
	}
	return text
}

// contextExceededText matches provider errors about a conversation that no longer fits the model's context window: Claude's "Prompt is too long", OpenAI's context_length_exceeded and "maximum context length", Codex contextWindowExceeded, OpenCode's ContextOverflowError and ACP agents' "exceeds the context window".
var contextExceededText = regexp.MustCompile(`(?i)prompt is too long|context[ _-]?window[ _-]?exceeded|context_length_exceeded|maximum context length|context ?overflow|exceeds? the (?:model'?s? )?context (?:window|length|limit)|input is too long for (?:the )?requested model`)

func containsASCIIFold(s, lower string) bool {
	n := len(lower)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := lower[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c == first && strings.EqualFold(s[i:i+n], lower) {
			return true
		}
	}
	return false
}

// isContextWindowExceeded classifies a turn failure as a context window overflow, next to the usage-limit classification: the provider's ContextWindowExceededError, or an error text that says so. A usage limit is never an overflow.
func isContextWindowExceeded(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var cw *providers.ContextWindowExceededError
	if errors.As(err, &cw) {
		return true
	}
	var limit *providers.UsageLimitError
	if errors.As(err, &limit) {
		return false
	}
	msg := err.Error()
	if !containsASCIIFold(msg, "context") && !containsASCIIFold(msg, "too long") {
		return false
	}
	return contextExceededText.MatchString(msg)
}
