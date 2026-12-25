//go:build !js

package agent

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Native context compaction, after Alma's and Amp's context compaction: /compact asks the provider to shrink its own session context, and the daemon compacts by itself once a finished turn filled the context window past the auto-compact threshold, or once a turn failed because the window overflowed, in which case the failed prompt is sent again ("compact then continue"). A compaction runs in the agent's turn slot, so prompts sent meanwhile queue behind it, and it is recorded as a TimelineCompaction row.

// compactCommand is the text a queued compaction shows; the instructions follow the command.
const compactCommand = "/compact"

// compactTurnPrefix starts the turn ID of a compaction running in the agent's turn slot.
const compactTurnPrefix = "compact-"

// compactionState is the per-agent compaction bookkeeping kept on liveAgent and guarded by its mutex.
type compactionState struct {
	// retryTurnID is the first turn after a compaction that answered a context window overflow, such as the resent prompt or the goal's next turn; overflowing again surfaces the error instead of compacting once more.
	retryTurnID string
	// resendPending marks that an overflow compaction was queued, so the next turn that starts becomes retryTurnID.
	resendPending bool
	// finishedLast marks that a manual compaction succeeded after the last turn, so the agent's latest work is the compaction.
	finishedLast bool
}

// SetAutoCompactDefault registers where the manager reads the daemon's auto-compact setting.
func (m *Manager) SetAutoCompactDefault(fn func() protocol.AutoCompactConfig) {
	m.mu.Lock()
	m.autoCompactDefault = fn
	m.mu.Unlock()
}

// compactionInputs are the daemon setting and provider registry compaction decisions read. Fetch them before taking an agent's lock: m.mu is always taken before la.mu.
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

// autoCompactLocked reports whether the turn that just completed left the context window at or past the agent's auto-compact threshold, so the daemon compacts before the next queued prompt or goal turn runs. It never compacts while the agent waits on a permission or a question, or when a compaction is already next. Caller holds la.mu.
func (in compactionInputs) autoCompactLocked(la *liveAgent) bool {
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
func (m *Manager) queueOverflowCompactionLocked(la *liveAgent, in compactionInputs, turnID string, turnErr error) bool {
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
			Source:      &protocol.AgentMessageSource{Kind: protocol.AgentMessageKindCompactRetry, AgentID: la.snap.ID},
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

// Compact compacts an agent's provider context, right away when it is idle and right after its running turn otherwise. A provider that cannot compact natively changes nothing and reports Unsupported; Handoff instead starts a fresh provider session seeded with the conversation's chat history.
func (m *Manager) Compact(req protocol.AgentCompactRequest) (protocol.AgentCompactResponse, error) {
	la, ok := m.lookup(req.AgentID)
	if !ok {
		return protocol.AgentCompactResponse{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	if req.Handoff {
		snap, err := m.startFreshWithHandoff(la, req.AgentID)
		return protocol.AgentCompactResponse{Agent: snap}, err
	}
	in := m.compactionInputs()
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	if !in.supports(snap.Provider) {
		return protocol.AgentCompactResponse{Agent: snap, Unsupported: true}, nil
	}
	idle := snap.Status != protocol.AgentStatusRunning && snap.Status != protocol.AgentStatusInitializing
	if idle && snap.Persistence == nil {
		return protocol.AgentCompactResponse{}, errors.New("there is nothing to compact yet: the agent has no provider session")
	}
	out, err := m.sendMessage(protocol.SendAgentMessageRequest{AgentID: req.AgentID, Text: compactText(req.Instructions)}, &protocol.AgentMessageSource{Kind: protocol.AgentMessageKindCompaction, AgentID: req.AgentID, Event: protocol.CompactionManual})
	return protocol.AgentCompactResponse{Agent: out}, err
}

// SetAgentAutoCompact sets or clears an agent's auto-compact override.
func (m *Manager) SetAgentAutoCompact(req protocol.AgentAutoCompactSetRequest) (protocol.AgentSnapshot, error) {
	la, ok := m.lookup(req.AgentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	var setting *protocol.AutoCompactSetting
	if req.Setting != nil {
		if err := protocol.ValidateAutoCompactThreshold(req.Setting.ThresholdPercent); err != nil {
			return protocol.AgentSnapshot{}, err
		}
		cp := *req.Setting
		setting = &cp
	}
	la.mu.Lock()
	la.snap.AutoCompact = setting
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(snap)
	return snap, nil
}

// startFreshWithHandoff drops an idle agent's provider session and seeds its next turn with the conversation's chat history, for a provider that cannot compact natively.
func (m *Manager) startFreshWithHandoff(la *liveAgent, agentID string) (protocol.AgentSnapshot, error) {
	snap, _ := m.Get(agentID)
	rows, err := m.activeTimeline(snap.ID)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	budget := m.handoffBudgetTokens(snap.Provider, snap.Model)
	handoff := chatHistoryHandoff(snap.ID, budget, rows, chatHistoryCompacted, 0, "", "")
	if handoff == "" {
		return protocol.AgentSnapshot{}, errors.New("there is no conversation to hand off yet")
	}
	la.mu.Lock()
	switch {
	case la.rewinding || la.snap.Status == protocol.AgentStatusRunning || la.snap.Status == protocol.AgentStatusInitializing:
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, errors.New("the agent is working; start fresh once its turn ends")
	case la.snap.Status == protocol.AgentStatusClosed:
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, errors.New("agent is closed")
	}
	if err := movePromptErrLocked(la); err != nil {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, err
	}
	la.snap.Persistence = nil
	m.setPendingHandoffLocked(la, handoff)
	before := 0
	if la.snap.Usage != nil {
		before = la.snap.Usage.ContextWindowUsed
	}
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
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

// startCompactionLocked starts the compaction a dispatched /compact asked for in the agent's turn slot. Caller holds la.mu, which it releases.
func (m *Manager) startCompactionLocked(la *liveAgent, text, trigger string) (protocol.AgentSnapshot, error) {
	if trigger == "" {
		trigger = protocol.CompactionManual
	}
	instructions := compactInstructions(text)
	turnID := compactTurnPrefix + uuid.NewString()[:8]
	la.beginTurnUsageLocked()
	la.snap.Status = protocol.AgentStatusRunning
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

// noteCompactionRow records a compaction row as the agent's latest and streams it.
func (m *Manager) noteCompactionRow(la *liveAgent, row protocol.TimelineRow) protocol.AgentSnapshot {
	la.mu.Lock()
	if row.Sequence > la.snap.LastSequence {
		la.snap.LastSequence = row.Sequence
	}
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	m.broadcastStream(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, AgentID: snap.ID, TurnID: row.Item.TurnID, Row: &row, Timestamp: row.Timestamp})
	return snap
}

// executeCompaction asks the agent's provider to compact its session and settles the compaction.
func (m *Manager) executeCompaction(ctx context.Context, la *liveAgent, turnID string, row protocol.TimelineRow) {
	la.mu.Lock()
	snap := la.snap
	sysPrompt := la.systemPrompt
	agentEnv := la.env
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
	req := providers.CompactRequest{TurnRequest: m.turnRequest(la, snap, sysPrompt, agentEnv, turnID, sink), Instructions: row.Item.Compaction.Instructions}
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
func (m *Manager) endCompaction(la *liveAgent, snap protocol.AgentSnapshot, sink *managerSink, row protocol.TimelineRow, startedAt time.Time, res providers.TurnResult, err error) {
	if errors.Is(err, providers.ErrTurnDetached) {
		sink.leave()
		m.leaveTurn(snap.ID, sink.turnID)
		return
	}
	sink.finalize(time.Since(startedAt).Milliseconds(), snap.Model, nil)
	m.finishCompaction(la, sink.turnID, row, startedAt, &res, err)
	res.Settled()
}

// finishCompaction settles compaction turnID: it records the tokens before and after on its row, counts a success, and hands the agent to whatever waits next: the queued prompt (such as one resent after an overflow) or the goal's next turn.
func (m *Manager) finishCompaction(la *liveAgent, turnID string, row protocol.TimelineRow, startedAt time.Time, res *providers.TurnResult, compactErr error) {
	// A compaction the stall watchdog stopped failed; its provider only reports the interrupt.
	compactErr = turnErrAfterStall(la, turnID, compactErr)
	waits := m.turnWaits(la, compactErr)
	la.mu.Lock()
	if la.snap.ActiveTurnID != turnID {
		la.mu.Unlock()
		return
	}
	la.cancelTurn = nil
	la.snap.ActiveTurnID = ""
	la.snap.TurnStartedAt = nil
	la.snap.Activity = ""
	la.snap.PendingPermissions = nil
	la.snap.PendingQuestions = nil
	detail := *row.Item.Compaction
	detail.DurationMs = max(time.Since(startedAt).Milliseconds(), 1)
	var usage *protocol.AgentUsage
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
	var next *protocol.QueuedMessage
	canceled := errors.Is(compactErr, context.Canceled)
	switch {
	case canceled:
		la.snap.Status = protocol.AgentStatusIdle
		detail.Canceled = true
		if la.compact.resendPending {
			// The overflowed turn was handed over to this compaction, so stopping it stops that turn's prompt.
			la.lastTurnCanceled = true
		}
		dropCompactRetryLocked(la)
		if la.dispatchAfterCancel && !la.rewinding && len(la.snap.QueuedMessages) > 0 {
			q := la.snap.QueuedMessages[0]
			la.snap.QueuedMessages = la.snap.QueuedMessages[1:]
			next = &q
		}
	case compactErr != nil:
		la.snap.Status = protocol.AgentStatusError
		reason := m.redactorFor(la.snap.WorkspaceID).Redact(compactErr.Error())
		la.snap.LastError = reason
		if detail.Trigger == protocol.CompactionOverflow {
			la.snap.LastError = "The context window overflowed and compacting it failed: " + reason
		}
		detail.Error = reason
		dropCompactRetryLocked(la)
	default:
		la.snap.Status = protocol.AgentStatusIdle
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
			q := la.snap.QueuedMessages[0]
			la.snap.QueuedMessages = la.snap.QueuedMessages[1:]
			next = &q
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
	saved, _ := m.store.SaveAgent(la.snap)
	la.snap = saved
	waiters := la.finishChans
	la.finishChans = nil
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
		m.broadcastStream(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, AgentID: saved.ID, TurnID: turnID, Row: &row, Timestamp: time.Now().UTC()})
	}
	m.broadcastUpdate(saved)
	if attention != "" {
		m.broadcastAttention(AttentionSignal{Agent: saved, Reason: attention, UnreadSince: saved.AttentionTimestamp})
	}
	for _, ch := range waiters {
		close(ch)
	}
	m.notifyFinishSettled(saved, turnID, compactErr, next != nil || goalNext)

	switch {
	case next != nil:
		_, _ = m.deliverMessage(protocol.SendAgentMessageRequest{
			AgentID:          saved.ID,
			Text:             next.Text,
			Attachments:      next.Attachments,
			TurnStallMinutes: next.TurnStallMinutes,
		}, next.ClientMessageID, next.Source)
		handedOver()
	case goalNext:
		m.continueGoal(saved.ID)
	}
}

// resending reports whether the prompt of a turn that overflowed the context window is still to be answered: it waits behind its compaction or runs again now.
func (c compactionState) resending(activeTurnID string) bool {
	return c.resendPending || c.retryTurnID != "" && c.retryTurnID == activeTurnID
}

// compactedUsage is the agent's usage after a compaction: the provider's report when it has the context window, otherwise the previous usage with the tokens the context holds now.
func compactedUsage(prev, reported *protocol.AgentUsage, after int) *protocol.AgentUsage {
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
func dropCompactRetryLocked(la *liveAgent) {
	la.compact.resendPending = false
	q := la.snap.QueuedMessages
	if len(q) > 0 && q[0].Source != nil && q[0].Source.Kind == protocol.AgentMessageKindCompactRetry {
		la.snap.QueuedMessages = q[1:]
	}
}

// compactionQueued is a compaction the daemon queues by itself, for trigger CompactionAuto or CompactionOverflow.
func compactionQueued(agentID, trigger, instructions string) protocol.QueuedMessage {
	return protocol.QueuedMessage{
		ID:        "q-" + uuid.NewString()[:8],
		Text:      compactText(instructions),
		CreatedAt: time.Now().UTC(),
		Source:    &protocol.AgentMessageSource{Kind: protocol.AgentMessageKindCompaction, AgentID: agentID, Event: trigger},
	}
}

// isCompactionSource reports whether a message source marks a queued compaction.
func isCompactionSource(src *protocol.AgentMessageSource) bool {
	return src != nil && src.Kind == protocol.AgentMessageKindCompaction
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
	return contextExceededText.MatchString(err.Error())
}
