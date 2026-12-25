//go:build !js

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Goal mode, ported from Cindy's goal host (apps/desktop/src/main/goal-host/controller.ts, directive.ts, verdict.ts): each goal turn appends a directive to the prompt asking the agent to end with a fenced JSON verdict, and the daemon, not the model, decides from it and the guard rails whether to send the next goal turn.

// goalFailureReasonLimit bounds the turn error recorded as the reason of a blocked goal.
const goalFailureReasonLimit = 300

// goalRun is the per-agent goal bookkeeping kept on liveAgent and guarded by its mutex.
type goalRun struct {
	// toolUse records that the running turn called a tool, which is what counts as progress.
	toolUse bool
}

// goalVerdict is the verdict an agent ended a goal turn with.
type goalVerdict struct {
	status string
	reason string
}

var (
	// goalFencedBlock matches each fenced block, with an optional json language tag.
	goalFencedBlock = regexp.MustCompile("(?is)```(?:jsonc?)?[ \\t]*\\n?(.*?)```")
	// goalBareObject matches an unfenced flat object that names goal_status.
	goalBareObject = regexp.MustCompile(`\{[^{}]*"goal_status"[^{}]*\}`)
)

// parseGoalVerdict reads the verdict a goal turn ended with: the last fenced JSON block with a valid goal_status, else the last bare object naming one. It never infers a verdict from prose.
func parseGoalVerdict(text string) (goalVerdict, bool) {
	var last goalVerdict
	found := false
	for _, m := range goalFencedBlock.FindAllStringSubmatch(text, -1) {
		if v, ok := decodeGoalVerdict(m[1]); ok {
			last, found = v, true
		}
	}
	if found {
		return last, true
	}
	for _, m := range goalBareObject.FindAllString(text, -1) {
		if v, ok := decodeGoalVerdict(m); ok {
			last, found = v, true
		}
	}
	return last, found
}

func decodeGoalVerdict(candidate string) (goalVerdict, bool) {
	var raw struct {
		Status string `json:"goal_status"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(candidate)), &raw); err != nil {
		return goalVerdict{}, false
	}
	switch raw.Status {
	case protocol.GoalVerdictComplete, protocol.GoalVerdictContinue, protocol.GoalVerdictBlocked:
		return goalVerdict{status: raw.Status, reason: strings.TrimSpace(raw.Reason)}, true
	}
	return goalVerdict{}, false
}

// goalDirective is the prompt of goal turn number turn: the objective, the last status note and the verdict contract. It is a user-message suffix rather than a system prompt, so it does not disturb the provider's prompt cache.
func goalDirective(g protocol.AgentGoal, turn int) string {
	var b strings.Builder
	b.WriteString("[Goal] Turn " + strconv.Itoa(turn))
	if g.MaxTurns > 0 {
		b.WriteString(" of at most " + strconv.Itoa(g.MaxTurns))
	}
	if turn <= 1 {
		b.WriteString(". Work autonomously toward this goal across multiple turns until it is met:\n\n")
	} else {
		b.WriteString(". Continue working toward this goal:\n\n")
	}
	b.WriteString(g.Objective)
	if turn > 1 && g.LastReason != "" {
		b.WriteString("\n\nLast status note: " + g.LastReason)
	}
	b.WriteString("\n\n---\n")
	b.WriteString("When you finish working this turn, end your reply with EXACTLY this fenced block (and nothing after it):\n\n")
	b.WriteString("```json\n{\"goal_status\":\"complete|continue|blocked\",\"reason\":\"<one short sentence>\"}\n```\n\n")
	b.WriteString("Rules for the verdict:\n")
	b.WriteString("- \"complete\": the goal is verifiably done. Before claiming this, actually run the check (tests, build or similar) and show its output this turn; a completion without a check run this turn is not accepted.\n")
	b.WriteString("- \"continue\": real work remains; you made progress and want another turn.\n")
	b.WriteString("- \"blocked\": you cannot proceed without a person (a decision, a credential, or an action you are not permitted to take). Put what you need in \"reason\".\n")
	b.WriteString("Do real work with tools each turn, do not just chat. Emit the verdict block every turn.")
	return b.String()
}

// goalOutcome is what a finished turn tells the goal controller.
type goalOutcome struct {
	// goalTurn reports that the turn was a goal turn; a user's turn during the goal is not judged and does not count.
	goalTurn bool
	canceled bool
	// continues reports that queued input runs next, ahead of the goal.
	continues bool
	err       error
	limited   *protocol.AgentUsageLimit
	toolUse   bool
	tokens    int
	verdict   *goalVerdict
}

// decideGoal returns the goal after a turn, whether the next goal turn should start, and whether the goal was achieved. It is pure: the guard rails, in order, are the token budget, the turn limit and the no-progress limit, each only when set.
func decideGoal(g protocol.AgentGoal, o goalOutcome) (protocol.AgentGoal, bool) {
	next := g
	next.RunID = ""
	if o.goalTurn && o.tokens > 0 {
		next.TokensUsed += o.tokens
	}
	pausedByUser := g.Status == protocol.GoalPaused
	switch {
	case o.canceled && o.continues:
		// The turn was replaced by queued input (an interrupt); the goal continues after it.
		return next, false
	case o.canceled:
		next.Status = protocol.GoalPaused
		return next, false
	case o.err != nil && o.limited != nil:
		next.Status = protocol.GoalUsageLimited
		next.ResetAt = o.limited.ResetAt
		return next, false
	case o.err != nil:
		next.Status = protocol.GoalBlocked
		next.LastReason = clip(strings.TrimSpace(o.err.Error()), goalFailureReasonLimit)
		return next, false
	case !o.goalTurn:
		// The user's own turn succeeded, so an account limit the goal waited for has recovered.
		next.Status = protocol.GoalActive
		next.ResetAt = nil
		return next, !o.continues
	}

	v := o.verdict
	if v != nil && v.status == protocol.GoalVerdictComplete && !o.toolUse {
		// Completion has to be backed by a check run this turn; the next turn is told so.
		v = &goalVerdict{status: protocol.GoalVerdictContinue, reason: "Completion was not accepted because no check ran in that turn. Run the verification this turn and show its output."}
	}
	switch {
	case v != nil && v.status == protocol.GoalVerdictComplete:
		next.Status = protocol.GoalComplete
		next.LastReason = v.reason
		return next, false
	case v != nil && v.status == protocol.GoalVerdictBlocked:
		next.Status = protocol.GoalBlocked
		next.LastReason = v.reason
		return next, false
	}
	if o.toolUse && v != nil {
		next.NoProgressStreak = 0
	} else {
		next.NoProgressStreak++
	}
	next.LastReason = ""
	if v != nil {
		next.LastReason = v.reason
	}
	switch {
	case next.BudgetTokens > 0 && next.TokensUsed >= next.BudgetTokens, next.MaxTurns > 0 && next.Turns >= next.MaxTurns:
		next.Status = protocol.GoalBudgetLimited
		return next, false
	case next.NoProgressLimit > 0 && next.NoProgressStreak >= next.NoProgressLimit:
		next.Status = protocol.GoalPaused
		return next, false
	case pausedByUser:
		return next, false
	}
	next.Status = protocol.GoalActive
	return next, !o.continues
}

// goalBudgetSpent reports whether the goal's turn or token limit leaves no room for another turn.
func goalBudgetSpent(g protocol.AgentGoal) bool {
	return (g.MaxTurns > 0 && g.Turns >= g.MaxTurns) || (g.BudgetTokens > 0 && g.TokensUsed >= g.BudgetTokens)
}

// SetGoal sets or replaces an agent's goal and, when the agent is free, starts its first goal turn. A turn already running is not judged against the new goal; the goal starts once it ends.
func (m *Manager) SetGoal(req protocol.AgentGoalSetRequest) (protocol.AgentSnapshot, error) {
	objective, err := protocol.NormalizeGoalObjective(req.Objective)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	if err := protocol.ValidateGoalLimits(req.MaxTurns, req.BudgetTokens, req.NoProgressLimit); err != nil {
		return protocol.AgentSnapshot{}, err
	}
	la, ok := m.lookup(req.AgentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	la.mu.Lock()
	if la.deleted || la.snap.Archived || la.snap.Status == protocol.AgentStatusClosed {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q is archived or closed", req.AgentID)
	}
	if err := movePromptErrLocked(la); err != nil {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, err
	}
	la.snap.Goal = &protocol.AgentGoal{
		Objective:       objective,
		Status:          protocol.GoalActive,
		StartedAt:       time.Now().UTC(),
		MaxTurns:        req.MaxTurns,
		BudgetTokens:    req.BudgetTokens,
		NoProgressLimit: req.NoProgressLimit,
	}
	snap, err := m.saveGoalLocked(la)
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(snap)
	m.continueGoal(req.AgentID)
	snap, _ = m.Get(req.AgentID)
	return snap, nil
}

// UpdateGoal pauses or resumes an agent's goal or changes its objective or limits. Resuming a goal stopped by its turn or token limit needs a higher limit first.
func (m *Manager) UpdateGoal(req protocol.AgentGoalUpdateRequest) (protocol.AgentSnapshot, error) {
	la, ok := m.lookup(req.AgentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	la.mu.Lock()
	if la.snap.Goal == nil {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q has no goal", req.AgentID)
	}
	next := *la.snap.Goal
	if err := patchGoal(&next, req); err != nil {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, err
	}
	resume := false
	if req.Paused != nil {
		switch {
		case *req.Paused && (next.Status == protocol.GoalActive || next.Status == protocol.GoalUsageLimited):
			if next.Status == protocol.GoalUsageLimited {
				// The continuation at reset exists for the goal turn, and an explicit pause wins over it.
				la.cancelUsageResumeLocked()
				next.ResetAt = nil
			}
			next.Status = protocol.GoalPaused
		case !*req.Paused && next.Status != protocol.GoalActive:
			if goalBudgetSpent(next) {
				la.mu.Unlock()
				return protocol.AgentSnapshot{}, errors.New("the goal used its turn limit or token budget; raise the limit to resume it")
			}
			next.Status = protocol.GoalActive
			next.NoProgressStreak = 0
			next.ResetAt = nil
			resume = true
		}
	}
	la.snap.Goal = &next
	limitRun := ""
	if resume && la.snap.UsageLimit.WaitingForReset() {
		limitRun = la.snap.UsageLimit.RunID
	}
	snap, err := m.saveGoalLocked(la)
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(snap)
	if resume {
		if limitRun != "" {
			// Resuming a goal that waits for its usage limit continues the limited turn now.
			if err := m.resumeAfterUsageLimit(req.AgentID, limitRun, true); err != nil {
				return protocol.AgentSnapshot{}, err
			}
		} else {
			m.continueGoal(req.AgentID)
		}
		snap, _ = m.Get(req.AgentID)
	}
	return snap, nil
}

// patchGoal applies the objective and limit changes of req to g.
func patchGoal(g *protocol.AgentGoal, req protocol.AgentGoalUpdateRequest) error {
	if req.Objective != nil {
		objective, err := protocol.NormalizeGoalObjective(*req.Objective)
		if err != nil {
			return err
		}
		g.Objective = objective
	}
	if req.MaxTurns != nil {
		g.MaxTurns = *req.MaxTurns
	}
	if req.BudgetTokens != nil {
		g.BudgetTokens = *req.BudgetTokens
	}
	if req.NoProgressLimit != nil {
		g.NoProgressLimit = *req.NoProgressLimit
	}
	return protocol.ValidateGoalLimits(g.MaxTurns, g.BudgetTokens, g.NoProgressLimit)
}

// ClearGoal removes an agent's goal and stops the goal turn running now; a turn the user started keeps running.
func (m *Manager) ClearGoal(agentID string) (protocol.AgentSnapshot, error) {
	la, ok := m.lookup(agentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	g := la.snap.Goal
	if g == nil {
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	}
	stopTurn := g.RunID != "" && g.RunID == la.snap.ActiveTurnID
	if g.Status == protocol.GoalUsageLimited {
		la.cancelUsageResumeLocked()
	}
	la.snap.Goal = nil
	snap, err := m.saveGoalLocked(la)
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(snap)
	if stopTurn {
		if err := m.Abort(agentID); err != nil {
			return protocol.AgentSnapshot{}, err
		}
		snap, _ = m.Get(agentID)
	}
	return snap, nil
}

// saveGoalLocked persists la's snapshot after a goal change. Caller holds la.mu.
func (m *Manager) saveGoalLocked(la *liveAgent) (protocol.AgentSnapshot, error) {
	saved, err := m.store.SaveAgent(la.snap)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	la.snap = saved
	return saved, nil
}

// pauseGoalLocked pauses a goal that would otherwise continue by itself, for a stop, an archive or a daemon restart. Caller holds la.mu and saves the snapshot; it reports whether the goal changed.
func pauseGoalLocked(snap *protocol.AgentSnapshot) bool {
	g := snap.Goal
	if g == nil || (g.Status != protocol.GoalActive && g.Status != protocol.GoalUsageLimited) {
		return false
	}
	next := *g
	next.Status = protocol.GoalPaused
	next.RunID = ""
	next.ResetAt = nil
	snap.Goal = &next
	return true
}

// pauseGoal pauses an agent's goal after a stop request that found no running turn.
func (m *Manager) pauseGoal(la *liveAgent) {
	la.mu.Lock()
	if !pauseGoalLocked(&la.snap) {
		la.mu.Unlock()
		return
	}
	snap, err := m.saveGoalLocked(la)
	la.mu.Unlock()
	if err == nil {
		m.broadcastUpdate(snap)
	}
}

// beginGoalTurnLocked records whether the turn turnID that is starting is a goal turn and returns the details of its goal row, or nil. A usage-limit continuation of a goal that waited for its reset carries the goal on without counting another turn. Caller holds la.mu.
func (la *liveAgent) beginGoalTurnLocked(turnID string, src *protocol.AgentMessageSource) *protocol.TimelineGoal {
	la.goal.toolUse = false
	g := la.snap.Goal
	if g == nil {
		return nil
	}
	next := *g
	var row *protocol.TimelineGoal
	switch {
	case src != nil && src.Kind == protocol.AgentMessageKindGoal:
		next.Turns++
		next.RunID = turnID
		row = &protocol.TimelineGoal{Objective: next.Objective, Turn: next.Turns, MaxTurns: next.MaxTurns}
	case src != nil && src.Kind == protocol.AgentMessageKindUsageResume && g.Status == protocol.GoalUsageLimited:
		next.Status = protocol.GoalActive
		next.ResetAt = nil
		next.RunID = turnID
	default:
		next.RunID = ""
	}
	la.snap.Goal = &next
	return row
}

// goalTurnItem is the activity row recorded for a goal turn the daemon started; its text is the full directive, so a usage-limit continuation can resend it.
func goalTurnItem(item protocol.TimelineItem, goal *protocol.TimelineGoal) protocol.TimelineItem {
	item.Type = protocol.TimelineGoalTurn
	item.Goal = goal
	return item
}

// goalCanStartLocked reports whether nothing else should run before the agent's next goal turn: no running turn, rewind, queued input, pending approval or question, cost cap or budget holding the agent, and no armed usage-limit continuation. Caller holds la.mu.
func (la *liveAgent) goalCanStartLocked() bool {
	s := la.snap
	switch {
	case la.deleted, la.rewinding, s.Archived:
		return false
	case s.Status == protocol.AgentStatusRunning, s.Status == protocol.AgentStatusInitializing, s.Status == protocol.AgentStatusClosed:
		return false
	case len(s.QueuedMessages) > 0, len(s.PendingPermissions) > 0, len(s.PendingQuestions) > 0:
		return false
	case s.Limits != nil && s.Limits.Stop.Holds():
		return false
	}
	return !s.UsageLimit.WaitingForReset()
}

// goalTurnReadyLocked reports whether the agent's goal is active and its next goal turn may start now. Caller holds la.mu.
func (la *liveAgent) goalTurnReadyLocked() bool {
	return la.snap.Goal != nil && la.snap.Goal.Status == protocol.GoalActive && la.goalCanStartLocked()
}

// continueGoal sends the agent's next goal turn when its goal is active and nothing else waits to run. A child waiting for its parent's answer continues once the reply's turn ends.
func (m *Manager) continueGoal(agentID string) {
	if _, waiting := m.OpenParentQuestion(agentID); waiting {
		return
	}
	la, ok := m.lookup(agentID)
	if !ok {
		return
	}
	la.mu.Lock()
	g := la.snap.Goal
	if !la.goalTurnReadyLocked() {
		la.mu.Unlock()
		return
	}
	text := goalDirective(*g, g.Turns+1)
	la.mu.Unlock()
	_, err := m.sendMessage(protocol.SendAgentMessageRequest{AgentID: agentID, Text: text}, &protocol.AgentMessageSource{Kind: protocol.AgentMessageKindGoal, AgentID: agentID})
	if err == nil {
		return
	}
	la.mu.Lock()
	if la.snap.Goal == nil || la.snap.Goal.Status != protocol.GoalActive {
		la.mu.Unlock()
		return
	}
	next := *la.snap.Goal
	next.Status = protocol.GoalBlocked
	next.LastReason = clip(err.Error(), goalFailureReasonLimit)
	la.snap.Goal = &next
	snap, serr := m.saveGoalLocked(la)
	la.mu.Unlock()
	if serr == nil {
		m.broadcastUpdate(snap)
	}
}

// settleGoalLocked judges the turn turnID that just ended against the agent's goal. It returns whether the next goal turn should start and, when the goal was achieved, the summary for its divider; an achieved goal is removed. Caller holds la.mu, after the turn's status and usage limit are settled.
func (m *Manager) settleGoalLocked(la *liveAgent, turnID string, res *providers.TurnResult, turnErr error, continues bool) (bool, *protocol.TimelineGoal) {
	g := la.snap.Goal
	if g == nil || (g.Status != protocol.GoalActive && g.Status != protocol.GoalUsageLimited && g.RunID != turnID) {
		return false, nil
	}
	o := goalOutcome{
		goalTurn:  g.RunID == turnID,
		canceled:  errors.Is(turnErr, context.Canceled),
		continues: continues,
		toolUse:   la.goal.toolUse,
	}
	if turnErr != nil && !o.canceled {
		o.err = turnErr
		o.limited = la.snap.UsageLimit
	}
	if res != nil && res.Usage != nil {
		o.tokens = res.Usage.InputTokens + res.Usage.OutputTokens
	}
	if o.goalTurn && turnErr == nil {
		if v, ok := parseGoalVerdict(m.turnReplyText(la.snap.ID, turnID)); ok {
			o.verdict = &v
		}
	}
	next, fire := decideGoal(*g, o)
	if next.Status != protocol.GoalComplete {
		la.snap.Goal = &next
		return fire, nil
	}
	la.snap.Goal = nil
	return false, &protocol.TimelineGoal{
		Objective:  next.Objective,
		Turns:      next.Turns,
		TokensUsed: next.TokensUsed,
		DurationMs: time.Since(next.StartedAt).Milliseconds(),
		Reason:     next.LastReason,
	}
}

// recordGoalAchieved appends the divider that keeps a completed goal in the conversation.
func (m *Manager) recordGoalAchieved(snap protocol.AgentSnapshot, turnID string, goal *protocol.TimelineGoal) {
	row, err := m.store.AppendTimelineRow(snap.ID, snap.Epoch, protocol.TimelineItem{
		Type:   protocol.TimelineGoalAchieved,
		TurnID: turnID,
		Text:   goal.Objective,
		Goal:   goal,
	})
	if err != nil {
		return
	}
	m.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTimeline,
		AgentID:   snap.ID,
		TurnID:    turnID,
		Row:       &row,
		Timestamp: row.Timestamp,
	})
}

// turnReplyText joins the assistant replies of turn turnID, where the goal verdict is read from.
func (m *Manager) turnReplyText(agentID, turnID string) string {
	rows, err := m.store.TurnRows(agentID, turnID)
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, r := range rows {
		if r.Item.TurnID == turnID && r.Item.Type == protocol.TimelineAssistantMessage {
			b.WriteString(r.Item.Text)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// goalRowLine renders a goal turn or goal achieved row as one line of agent activity or chat history: the objective, not the directive the model received.
func goalRowLine(item protocol.TimelineItem, limit int) string {
	g := item.Goal
	if g == nil {
		return ""
	}
	if item.Type == protocol.TimelineGoalAchieved {
		return fmt.Sprintf("[Goal achieved in %d turns] %s", g.Turns, clip(g.Objective, limit))
	}
	return fmt.Sprintf("[Goal turn %d] %s", g.Turn, clip(g.Objective, limit))
}

// markToolUse records that the running turn called a tool.
func (s *managerSink) markToolUse() {
	if s.toolUseMarked.Load() || !s.toolUseMarked.CompareAndSwap(false, true) {
		return
	}
	s.la.mu.Lock()
	s.la.goal.toolUse = true
	s.la.mu.Unlock()
}
