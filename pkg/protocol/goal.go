package protocol

import (
	"errors"
	"strings"
	"time"
)

// Goal mode keeps an agent working toward an objective across turns: after each turn the daemon reads the agent's verdict and, unless the goal is met, blocked or out of budget, sends the next goal turn itself (Cindy goal mode, apps/desktop/src/main/goal-host).
const (
	MsgAgentGoalSetReq     = "agent.goal.set.request"
	MsgAgentGoalSetResp    = "agent.goal.set.response"
	MsgAgentGoalUpdateReq  = "agent.goal.update.request"
	MsgAgentGoalUpdateResp = "agent.goal.update.response"
	MsgAgentGoalClearReq   = "agent.goal.clear.request"
	MsgAgentGoalClearResp  = "agent.goal.clear.response"
)

// Goal states.
const (
	// GoalActive keeps sending goal turns.
	GoalActive = "active"
	// GoalPaused stops after the user paused or stopped the agent, or after too many turns without progress; resuming continues the goal.
	GoalPaused = "paused"
	// GoalBlocked stops because the agent reported it needs a person, or a goal turn failed.
	GoalBlocked = "blocked"
	// GoalComplete is the agent's verified completion; the goal is removed once the completion divider is recorded.
	GoalComplete = "complete"
	// GoalBudgetLimited stops at the goal's turn or token limit; raising the limit lets it resume.
	GoalBudgetLimited = "budgetLimited"
	// GoalUsageLimited waits for the account usage limit to reset and continues with the agent's usage-limit continuation.
	GoalUsageLimited = "usageLimited"
)

// Verdicts an agent ends a goal turn with.
const (
	GoalVerdictComplete = "complete"
	GoalVerdictContinue = "continue"
	GoalVerdictBlocked  = "blocked"
)

// Upper bounds of the optional goal guard rails.
const (
	MaxGoalTurns           = 1000
	MaxGoalNoProgressLimit = 100
	MaxGoalObjectiveRunes  = 4000
)

// AgentGoal is the objective an agent keeps working toward and the controller's bookkeeping for it.
type AgentGoal struct {
	Objective string    `json:"objective"`
	Status    string    `json:"status"`
	StartedAt time.Time `json:"startedAt"`
	// Turns counts the goal turns sent so far, the running one included; messages the user sends during the goal do not count.
	Turns int `json:"turns"`
	// TokensUsed sums the input and output tokens of the goal turns.
	TokensUsed int `json:"tokensUsed,omitempty"`
	// NoProgressStreak counts consecutive goal turns without a tool call or a valid verdict.
	NoProgressStreak int `json:"noProgressStreak,omitempty"`
	// MaxTurns, BudgetTokens and NoProgressLimit are the optional guard rails; zero means no limit.
	MaxTurns        int `json:"maxTurns,omitempty"`
	BudgetTokens    int `json:"budgetTokens,omitempty"`
	NoProgressLimit int `json:"noProgressLimit,omitempty"`
	// LastReason is the reason of the last verdict or guard rail, shown on the goal chip and repeated in the next goal turn.
	LastReason string `json:"lastReason,omitempty"`
	// ResetAt is when the account usage limit of a usageLimited goal resets, when known.
	ResetAt *time.Time `json:"resetAt,omitempty"`
	// RunID is the goal turn running now; a turn with another ID is the user's and is not judged as a goal turn.
	RunID string `json:"runId,omitempty"`
}

// Stopped reports whether the goal waits for the user rather than continuing by itself.
func (g *AgentGoal) Stopped() bool {
	return g != nil && (g.Status == GoalPaused || g.Status == GoalBlocked || g.Status == GoalBudgetLimited)
}

// TimelineGoal details a goal timeline row: the goal turn a TimelineGoalTurn row starts, or the summary a TimelineGoalAchieved divider records.
type TimelineGoal struct {
	Objective string `json:"objective,omitempty"`
	// Turn is the number of the goal turn a TimelineGoalTurn row starts; Turns is how many goal turns a TimelineGoalAchieved goal took.
	Turn       int    `json:"turn,omitempty"`
	MaxTurns   int    `json:"maxTurns,omitempty"`
	Turns      int    `json:"turns,omitempty"`
	TokensUsed int    `json:"tokensUsed,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// AgentGoalSetRequest sets or replaces an agent's goal and starts working on it once the agent is free. Zero limits mean no limit.
type AgentGoalSetRequest struct {
	AgentID         string `json:"agentId"`
	Objective       string `json:"objective"`
	MaxTurns        int    `json:"maxTurns,omitempty"`
	BudgetTokens    int    `json:"budgetTokens,omitempty"`
	NoProgressLimit int    `json:"noProgressLimit,omitempty"`
}

// AgentGoalUpdateRequest pauses (Paused true) or resumes (false) an agent's goal, or changes its objective or limits; a nil field is left unchanged and a zero limit removes it.
type AgentGoalUpdateRequest struct {
	AgentID         string  `json:"agentId"`
	Paused          *bool   `json:"paused,omitempty"`
	Objective       *string `json:"objective,omitempty"`
	MaxTurns        *int    `json:"maxTurns,omitempty"`
	BudgetTokens    *int    `json:"budgetTokens,omitempty"`
	NoProgressLimit *int    `json:"noProgressLimit,omitempty"`
}

// AgentGoalClearRequest removes an agent's goal and stops a goal turn that is running.
type AgentGoalClearRequest struct {
	AgentID string `json:"agentId"`
}

// AgentGoalResponse returns the agent after a goal request.
type AgentGoalResponse struct {
	Agent AgentSnapshot `json:"agent"`
}

// NormalizeGoalObjective trims an objective and checks it is set and not too long.
func NormalizeGoalObjective(objective string) (string, error) {
	objective = strings.TrimSpace(objective)
	switch {
	case objective == "":
		return "", errors.New("a goal objective is required")
	case len([]rune(objective)) > MaxGoalObjectiveRunes:
		return "", errors.New("the goal objective is too long")
	}
	return objective, nil
}

// ValidateGoalLimits checks the optional guard rails; zero means no limit.
func ValidateGoalLimits(maxTurns, budgetTokens, noProgressLimit int) error {
	switch {
	case maxTurns < 0 || maxTurns > MaxGoalTurns:
		return errors.New("the goal turn limit must be between 0 (no limit) and 1000")
	case budgetTokens < 0:
		return errors.New("the goal token budget cannot be negative")
	case noProgressLimit < 0 || noProgressLimit > MaxGoalNoProgressLimit:
		return errors.New("the goal no-progress limit must be between 0 (no limit) and 100")
	}
	return nil
}
