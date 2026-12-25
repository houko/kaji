//go:build !js

package agent

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Turn limits and agent budgets (Alma's run guard rails): every turn runs under a wall-time and a cost ceiling and is warned in the timeline at LimitWarnPercent; an agent whose lifetime cost reached its cap, or that used up its budget, keeps new prompts queued until the limit is raised. The limits come from the daemon's settings, overridden per agent (protocol.AgentLimits).

// limitContinuePrompt continues the work a limit stopped when nothing else waits in the queue.
const limitContinuePrompt = "Continue where you left off."

// limitCostSettle is how long a turn that reached its cost limit may take to end on its own before it is stopped: Claude reports a turn's cost only in its final result, so the report that crosses the limit usually arrives as the turn ends.
const limitCostSettle = 2 * time.Second

// maxLineageDepth bounds the parent chain walked to decide whether an agent descends from another.
const maxLineageDepth = 64

// limitState is the per-agent limit bookkeeping kept on liveAgent and guarded by its mutex.
type limitState struct {
	// lastCost is the provider's last reported cost; a turn's cost is the growth of this counter, and a drop means the provider's counter restarted.
	lastCost float64
	// waive is the limit kind the next turn may run past once ("Continue once").
	waive string
}

// turnLimitWatch holds the limit bookkeeping of every running turn. The zero value is ready to use.
type turnLimitWatch struct {
	mu sync.Mutex
	// config reads the daemon's limit settings; nil means no daemon limits.
	config func() protocol.DaemonConfig
	runs   map[string]*turnLimitRun
	// minute, slice, suspendGap, grace and settle default to the real durations; tests shrink them.
	minute, slice, suspendGap, grace, settle time.Duration
}

// turnLimitRun watches the time and cost of one running turn; its fields are guarded by turnLimitWatch.mu.
type turnLimitRun struct {
	agentID string
	turnID  string
	// settled is closed when the turn finishes; returned is closed when the provider returned from it, which can be a while before it finishes.
	settled  chan struct{}
	returned chan struct{}
	// minutes and maxCost are the turn's effective limits; 0 is none.
	minutes int
	maxCost float64
	// counter measures the turn's running time without paused or slept slices; its idle field is the time used.
	counter    stallCounter
	cost       float64
	timeWarned bool
	costWarned bool
	// stopping is set once a limit stops the turn, so the other limit does not stop it again.
	stopping bool
}

// turnLimitError ends a turn a limit stopped. It does not wrap context.Canceled, so the turn settles as failed rather than canceled.
type turnLimitError struct {
	limit protocol.TurnLimit
}

func (e *turnLimitError) Error() string { return e.limit.Text() }

// SetLimitConfig registers the source of the daemon's limit settings (turn_max_minutes, turn_max_cost_usd, agent_max_cost_usd, child_agent_default_budget) and of child_agent_model; it is read when agents are created and turns start and end.
func (m *Manager) SetLimitConfig(fn func() protocol.DaemonConfig) {
	m.limits.mu.Lock()
	m.limits.config = fn
	m.limits.mu.Unlock()
}

func (m *Manager) limitConfig() protocol.DaemonConfig {
	m.limits.mu.Lock()
	fn := m.limits.config
	m.limits.mu.Unlock()
	if fn == nil {
		return protocol.DaemonConfig{}
	}
	return fn()
}

// newStopID names a limit stop, so a card acting on it can tell whether it is still current.
func newStopID() string { return "lim-" + uuid.NewString()[:8] }

// limitHoldLocked returns the cost cap or budget that keeps the agent's next turn from starting, or nil, also when "Continue once" waived it. Caller holds la.mu.
func (la *liveAgent) limitHoldLocked(cfg protocol.DaemonConfig) *protocol.TurnLimit {
	if la.limits.waive == protocol.LimitCostCap || la.limits.waive == protocol.LimitBudget {
		return nil
	}
	return la.snap.Limits.Held(cfg)
}

// holdTurnLocked records that the agent's next turn waits for a raised limit, unless that stop is already recorded. It returns the new stop, which gets a timeline card and the budget attention, or nil. Caller holds la.mu and saves the snapshot.
func holdTurnLocked(la *liveAgent, held *protocol.TurnLimit, turnID string) *protocol.TurnLimit {
	next := *la.snap.Limits
	if next.Stop.Holds() && next.Stop.Kind == held.Kind && next.Stop.Measure == held.Measure {
		return nil
	}
	stop := *held
	stop.StopID = newStopID()
	stop.TurnID = turnID
	next.Stop = &stop
	la.snap.Limits = &next
	return &stop
}

// markHeldAttention marks an agent whose next turn waits for a raised limit unread with the budget reason.
func markHeldAttention(snap *protocol.AgentSnapshot, now time.Time) {
	snap.AttentionRequired = true
	snap.AttentionReason = protocol.AttentionBudget
	snap.AttentionTimestamp = &now
	// What it waited for can no longer start its next turn.
	snap.WaitingOn = nil
}

// beginTurnLimitsLocked starts the limits of a turn that is starting: the stop clears, the budget counts the turn, and the waiver of "Continue once" is taken. It returns the note appended to the prompt of a turn whose budget is nearly used, or "", and the waived limit kind. Caller holds la.mu.
func (la *liveAgent) beginTurnLimitsLocked() (note, waive string) {
	waive = la.limits.waive
	la.limits.waive = ""
	l := la.snap.Limits
	if l == nil {
		return "", waive
	}
	next := *l
	next.Stop = nil
	if next.Budget != nil {
		b := *next.Budget
		note = budgetNote(b)
		b.TurnsUsed++
		next.Budget = &b
	}
	la.snap.Limits = &next
	if la.snap.AttentionReason == protocol.AttentionBudget {
		la.snap.AttentionRequired = false
		la.snap.AttentionReason = ""
		la.snap.AttentionTimestamp = nil
	}
	return note, waive
}

// budgetNote tells an agent starting a turn that its budget is at least LimitWarnPercent used, counting the starting turn among those left; "" while it has room.
func budgetNote(b protocol.ChildBudget) string {
	if !b.Low() {
		return ""
	}
	var left []string
	if protocol.NearLimit(float64(b.TurnsUsed), float64(b.Turns)) {
		n := max(b.Turns-b.TurnsUsed, 0)
		unit := "turns"
		if n == 1 {
			unit = "turn"
		}
		left = append(left, fmt.Sprintf("%d %s (including this one)", n, unit))
	}
	if protocol.NearLimit(float64(b.TokensUsed), float64(b.Tokens)) {
		left = append(left, fmt.Sprintf("%d tokens", max(b.Tokens-b.TokensUsed, 0)))
	}
	if protocol.NearLimit(b.CostUsedUSD, b.CostUSD) {
		left = append(left, fmt.Sprintf("$%.2f", math.Max(b.CostUSD-b.CostUsedUSD, 0)))
	}
	return "[Kaji] Budget: " + strings.Join(left, ", ") + " left; finish your task and report your results."
}

// watchTurnLimits starts the limit bookkeeping of a turn that just started. Every turn is registered, so its cost counts toward the agent's cap and budget even without a turn limit; waive is the limit "Continue once" lifted for this turn.
func (m *Manager) watchTurnLimits(la *liveAgent, snap protocol.AgentSnapshot, turnID, waive string, cfg protocol.DaemonConfig) {
	minutes := snap.Limits.TurnMinutes(cfg)
	if waive == protocol.LimitTurnTime {
		minutes = 0
	}
	maxCost := snap.Limits.TurnCost(cfg)
	if waive == protocol.LimitTurnCost {
		maxCost = 0
	}
	m.limits.mu.Lock()
	defer m.limits.mu.Unlock()
	if old := m.limits.runs[snap.ID]; old != nil {
		delete(m.limits.runs, snap.ID)
		close(old.settled)
	}
	r := &turnLimitRun{agentID: snap.ID, turnID: turnID, settled: make(chan struct{}), returned: make(chan struct{}), minutes: minutes, maxCost: maxCost}
	if m.limits.runs == nil {
		m.limits.runs = make(map[string]*turnLimitRun)
	}
	m.limits.runs[snap.ID] = r
	if minutes <= 0 {
		return
	}
	slice := orDefault(m.limits.slice, turnStallSlice)
	limit := time.Duration(minutes) * orDefault(m.limits.minute, time.Minute)
	r.counter = newStallCounter(limit, slice, orDefault(m.limits.suspendGap, turnStallSuspendGap), wallNow())
	go m.runTurnTimeLimit(la, r, slice, orDefault(m.limits.grace, turnStallAbortGrace))
}

// settleTurnLimitsWatch stops the limit bookkeeping of a finished turn and returns the cost it counted.
func (m *Manager) settleTurnLimitsWatch(agentID, turnID string) float64 {
	m.limits.mu.Lock()
	defer m.limits.mu.Unlock()
	r := m.limits.runs[agentID]
	if r == nil || r.turnID != turnID {
		return 0
	}
	delete(m.limits.runs, agentID)
	close(r.settled)
	return r.cost
}

// turnLimitsReturned notes that the provider returned from turn turnID, so a cost limit its final usage report crossed no longer stops it.
func (m *Manager) turnLimitsReturned(agentID, turnID string) {
	m.limits.mu.Lock()
	defer m.limits.mu.Unlock()
	r := m.limits.runs[agentID]
	if r == nil || r.turnID != turnID {
		return
	}
	select {
	case <-r.returned:
	default:
		close(r.returned)
	}
}

// limitPaused reports whether the turn waits for the user (a permission, question or plan review), which does not count toward its wall time.
func limitPaused(la *liveAgent) bool {
	la.mu.Lock()
	defer la.mu.Unlock()
	return len(la.snap.PendingPermissions) > 0 || len(la.snap.PendingQuestions) > 0
}

// runTurnTimeLimit counts a turn's running time slice by slice, like the stall watchdog, so paused and slept slices do not count; it warns once at LimitWarnPercent and stops the turn at its limit.
func (m *Manager) runTurnTimeLimit(la *liveAgent, r *turnLimitRun, slice, grace time.Duration) {
	t := time.NewTimer(slice)
	defer t.Stop()
	minute := orDefault(m.limits.minute, time.Minute)
	for {
		select {
		case <-r.settled:
			return
		case <-t.C:
		}
		paused := limitPaused(la)
		m.limits.mu.Lock()
		expired := r.counter.tick(wallNow(), paused)
		lim := protocol.TurnLimit{Kind: protocol.LimitTurnTime, Measure: protocol.LimitMeasureMinutes, Limit: float64(r.minutes), Used: float64(r.counter.idle) / float64(minute), TurnID: r.turnID}
		var warn bool
		switch {
		case r.stopping:
			m.limits.mu.Unlock()
			return
		case expired:
			r.stopping = true
		case !r.timeWarned && protocol.NearLimit(lim.Used, lim.Limit):
			r.timeWarned = true
			warn = true
		}
		m.limits.mu.Unlock()
		if expired {
			m.stopTurnForLimit(la, r, lim, grace)
			return
		}
		if warn {
			m.recordLimitRow(la, limitNoticeItem(lim))
		}
		t.Reset(slice)
	}
}

// noteTurnUsage counts the cost a provider reported mid-turn toward the running turn, warns once at LimitWarnPercent of its cost limit and stops it at the limit. Usage without cost (a provider that reports only tokens) never counts, so cost limits do not apply to such providers.
func (m *Manager) noteTurnUsage(la *liveAgent, turnID string, u protocol.AgentUsage) {
	if u.TotalCostUSD <= 0 {
		return
	}
	la.mu.Lock()
	agentID := la.snap.ID
	delta := u.TotalCostUSD - la.limits.lastCost
	if delta < 0 {
		delta = u.TotalCostUSD
	}
	la.limits.lastCost = u.TotalCostUSD
	la.mu.Unlock()

	m.limits.mu.Lock()
	r := m.limits.runs[agentID]
	if r == nil || r.turnID != turnID {
		m.limits.mu.Unlock()
		return
	}
	r.cost += delta
	lim := protocol.TurnLimit{Kind: protocol.LimitTurnCost, Measure: protocol.LimitMeasureUSD, Limit: r.maxCost, Used: r.cost, TurnID: turnID}
	var stop, warn bool
	switch {
	case r.maxCost <= 0 || r.stopping:
	case r.cost >= r.maxCost:
		r.stopping = true
		stop = true
	case !r.costWarned && protocol.NearLimit(r.cost, r.maxCost):
		r.costWarned = true
		warn = true
	}
	m.limits.mu.Unlock()
	switch {
	case stop:
		// The provider reports usage from its own stream goroutine, which must not wait out the settle window or the abort grace.
		go m.stopTurnForCost(la, r, lim)
	case warn:
		m.recordLimitRow(la, limitNoticeItem(lim))
	}
}

// stopTurnForLimit stops a turn that reached its time or cost limit; it settles as failed with the limit as its reason.
func (m *Manager) stopTurnForLimit(la *liveAgent, r *turnLimitRun, lim protocol.TurnLimit, grace time.Duration) {
	lim.StopID = newStopID()
	m.stopTurn(la, r.agentID, r.turnID, r.settled, func() { m.settleTurnLimitsWatch(r.agentID, r.turnID) }, func(cause error) { m.finishTurn(la, r.turnID, nil, cause) }, grace, &turnLimitError{limit: lim})
}

// stopTurnForCost stops a turn that reached its cost limit unless it ends on its own within the settle window; a turn that ended gets the limit as a warning instead, so a finished reply does not read as a stopped turn.
func (m *Manager) stopTurnForCost(la *liveAgent, r *turnLimitRun, lim protocol.TurnLimit) {
	t := time.NewTimer(orDefault(m.limits.settle, limitCostSettle))
	defer t.Stop()
	select {
	case <-r.returned:
		m.recordLimitRow(la, limitNoticeItem(lim))
		return
	case <-r.settled:
		m.recordLimitRow(la, limitNoticeItem(lim))
		return
	case <-t.C:
	}
	m.stopTurnForLimit(la, r, lim, orDefault(m.limits.grace, turnStallAbortGrace))
}

// limitNoticeItem is the timeline warning of a turn nearing its limit.
func limitNoticeItem(lim protocol.TurnLimit) protocol.TimelineItem {
	return protocol.TimelineItem{Type: protocol.TimelineNotification, TurnID: lim.TurnID, Severity: "warning", Text: lim.Text(), Limit: &lim}
}

// limitStopItem is the timeline card of a cost cap or budget that holds the agent's next turn.
func limitStopItem(stop protocol.TurnLimit) protocol.TimelineItem {
	return protocol.TimelineItem{Type: protocol.TimelineError, TurnID: stop.TurnID, Text: stop.Text(), ErrorCode: protocol.ErrorCodeTurnLimit, Limit: &stop}
}

// recordLimitRow appends a limit row to the agent's timeline and streams it.
func (m *Manager) recordLimitRow(la *liveAgent, item protocol.TimelineItem) {
	la.mu.Lock()
	agentID, epoch := la.snap.ID, la.snap.Epoch
	la.mu.Unlock()
	row, err := m.store.AppendTimelineRow(agentID, epoch, item)
	if err != nil {
		return
	}
	m.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTimeline,
		AgentID:   agentID,
		TurnID:    item.TurnID,
		Row:       &row,
		Timestamp: row.Timestamp,
	})
}

// settleTurnLimitsLocked books what the finished turn turnID used toward the agent's cost and budget and records the stop it ended in: the turn limit that stopped it, or the cost cap or budget that now holds the next turn. It returns a newly held stop, whose card the caller appends; a turn limit's card is the turn's error row. Caller holds la.mu.
func (m *Manager) settleTurnLimitsLocked(la *liveAgent, turnID string, res *providers.TurnResult, turnErr error, cfg protocol.DaemonConfig) *protocol.TurnLimit {
	cost := m.settleTurnLimitsWatch(la.snap.ID, turnID)
	tokens := 0
	if res != nil && res.Usage != nil {
		tokens = res.Usage.InputTokens + res.Usage.OutputTokens
	}
	var limitErr *turnLimitError
	stopped := errors.As(turnErr, &limitErr)
	if la.snap.Limits == nil && cost == 0 && !stopped {
		return nil
	}
	next := protocol.AgentLimits{}
	if la.snap.Limits != nil {
		next = *la.snap.Limits
	}
	next.CostUsedUSD += cost
	if next.Budget != nil {
		b := *next.Budget
		b.TokensUsed += tokens
		b.CostUsedUSD += cost
		next.Budget = &b
	}
	if stopped {
		stop := limitErr.limit
		next.Stop = &stop
	}
	la.snap.Limits = &next
	held := next.Held(cfg)
	if held == nil {
		return nil
	}
	return holdTurnLocked(la, held, turnID)
}

// SetLimits changes an agent's own limits and, when that lifts the stop it is in, lets the stopped work continue: the next queued message, else a continuation of the stopped turn. callerAgentID is the agent asking through Kaji's MCP tools, which may only change the limits of agents it descends from; it is empty for user clients, which may change any agent's.
func (m *Manager) SetLimits(req protocol.AgentLimitsSetRequest, callerAgentID string) (protocol.AgentSnapshot, error) {
	if err := req.Validate(); err != nil {
		return protocol.AgentSnapshot{}, err
	}
	if req.ContinueOnce && req.StopID == "" {
		return protocol.AgentSnapshot{}, errors.New("continueOnce needs the stopId of the stop to continue past")
	}
	if callerAgentID != "" && !m.descendsFrom(req.AgentID, callerAgentID) {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %s can only change the limits of agents it created, not of %s", callerAgentID, req.AgentID)
	}
	la, ok := m.lookup(req.AgentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	cfg := m.limitConfig()
	la.mu.Lock()
	next := protocol.AgentLimits{}
	if la.snap.Limits != nil {
		next = *la.snap.Limits
	}
	stop := next.Stop
	if req.StopID != "" && (stop == nil || stop.StopID != req.StopID) {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("the limit stop %s is no longer current", req.StopID)
	}
	applyLimits(&next, req)
	resume := false
	switch {
	case stop == nil:
	case req.ContinueOnce:
		la.limits.waive = stop.Kind
		next.Stop = nil
		resume = true
	case stop.Holds():
		// Raising the limit from anywhere lets the queued work run.
		if next.Held(cfg) == nil {
			next.Stop = nil
			resume = true
		}
	case limitRaised(*stop, &next, cfg):
		next.Stop = nil
		resume = req.StopID != ""
	}
	la.snap.Limits = &next
	if next.Stop == nil && la.snap.AttentionReason == protocol.AttentionBudget {
		la.snap.AttentionRequired = false
		la.snap.AttentionReason = ""
		la.snap.AttentionTimestamp = nil
	}
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	if resume {
		// A held agent's last turn ended on its own, so lifting its hold runs what waits for it (the queue or a goal) and never invents a prompt; with nothing waiting, "Continue once" lets the next message through.
		if err := m.resumeAfterLimit(saved.ID, !stop.Holds()); err != nil {
			return protocol.AgentSnapshot{}, err
		}
		saved, _ = m.Get(saved.ID)
	}
	return saved, nil
}

// applyLimits applies the limit changes of req to l.
func applyLimits(l *protocol.AgentLimits, req protocol.AgentLimitsSetRequest) {
	if req.Inherit {
		l.TurnMaxMinutes, l.TurnMaxCostUSD, l.MaxCostUSD = nil, nil, nil
	}
	if req.TurnMaxMinutes != nil {
		v := *req.TurnMaxMinutes
		l.TurnMaxMinutes = &v
	}
	if req.TurnMaxCostUSD != nil {
		v := *req.TurnMaxCostUSD
		l.TurnMaxCostUSD = &v
	}
	if req.MaxCostUSD != nil {
		v := *req.MaxCostUSD
		l.MaxCostUSD = &v
	}
	if req.Budget != nil {
		if req.Budget.IsZero() {
			l.Budget = nil
			return
		}
		b := protocol.ChildBudget{}
		if l.Budget != nil {
			b = *l.Budget
		}
		b.Turns, b.Tokens, b.CostUSD = req.Budget.Turns, req.Budget.Tokens, req.Budget.CostUSD
		l.Budget = &b
	}
}

// limitRaised reports whether l gives the turn limit that made stop more room than it had.
func limitRaised(stop protocol.TurnLimit, l *protocol.AgentLimits, cfg protocol.DaemonConfig) bool {
	var limit float64
	switch stop.Kind {
	case protocol.LimitTurnTime:
		limit = float64(l.TurnMinutes(cfg))
	case protocol.LimitTurnCost:
		limit = l.TurnCost(cfg)
	default:
		return false
	}
	return limit == 0 || limit > stop.Limit
}

// resumeAfterLimit continues an agent whose stop was lifted: its next queued message runs, else, when continueTurn is set (a turn limit stopped the turn), the stopped work continues with a prompt, else a waiting goal takes its next turn.
func (m *Manager) resumeAfterLimit(agentID string, continueTurn bool) error {
	snap, ok := m.Get(agentID)
	if !ok {
		return fmt.Errorf("agent %q not found", agentID)
	}
	if snap.Status == protocol.AgentStatusRunning || snap.Status == protocol.AgentStatusInitializing {
		return nil
	}
	if len(snap.QueuedMessages) > 0 {
		_, err := m.PromoteQueuedMessageNow(agentID, snap.QueuedMessages[0].ID)
		return err
	}
	if continueTurn {
		_, err := m.SendMessage(protocol.SendAgentMessageRequest{AgentID: agentID, Text: limitContinuePrompt})
		return err
	}
	m.continueGoal(agentID)
	return nil
}

// descendsFrom reports whether agentID was created, directly or through its children, by ancestorID.
func (m *Manager) descendsFrom(agentID, ancestorID string) bool {
	id := agentID
	for range maxLineageDepth {
		snap, ok := m.Get(id)
		if !ok || snap.ParentAgentID == "" {
			return false
		}
		if snap.ParentAgentID == ancestorID {
			return true
		}
		id = snap.ParentAgentID
	}
	return false
}

// createLimits is the limits a new agent starts with: the budget the request gives, else, for an agent another agent creates, the daemon's child_agent_default_budget.
func createLimits(req protocol.CreateAgentRequest, cfg protocol.DaemonConfig) (*protocol.AgentLimits, error) {
	budget := req.Budget
	if budget == nil && req.CallerAgentID != "" {
		budget = &cfg.ChildAgentDefaultBudget
	}
	if budget == nil || budget.IsZero() {
		return nil, nil
	}
	if err := budget.Validate(); err != nil {
		return nil, err
	}
	return &protocol.AgentLimits{Budget: &protocol.ChildBudget{Turns: budget.Turns, Tokens: budget.Tokens, CostUSD: budget.CostUSD}}, nil
}

// OnUsage implements providers.EventSink: the latest usage shows on the agent, and its cost counts toward the turn's limits.
func (s *managerSink) OnUsage(usage protocol.AgentUsage) {
	s.la.mu.Lock()
	s.la.snap.Usage = &usage
	s.la.mu.Unlock()
	s.mgr.noteTurnUsage(s.la, s.turnID, usage)
}
