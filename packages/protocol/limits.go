package protocol

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// Turn limits and agent budgets keep unattended agents from running away with time or money (Alma's per-run guard rails): each turn has a wall-time and a cost ceiling, each agent an optional lifetime cost cap, and child agents a budget of turns, tokens and cost they are warned about before it runs out.
const (
	MsgAgentLimitsSetReq  = "agent.limits.set.request"
	MsgAgentLimitsSetResp = "agent.limits.set.response"
)

// MaxTurnMaxMinutes caps the per-turn wall-time limit at one day.
const MaxTurnMaxMinutes = 1440

// LimitWarnPercent is the share of a limit at which the agent's timeline or its next prompt carries a warning.
const LimitWarnPercent = 80

// ErrorCodeTurnLimit marks the timeline row of a turn a limit stopped, or of an agent a cost cap or budget holds.
const ErrorCodeTurnLimit = "turn_limit"

// AttentionBudget is the attention reason of an agent whose cost cap or budget holds its next turn.
const AttentionBudget = "budget"

// Limit kinds.
const (
	// LimitTurnTime stops a turn that ran longer than its wall-time limit.
	LimitTurnTime = "turn_time"
	// LimitTurnCost stops a turn that cost more than its cost limit.
	LimitTurnCost = "turn_cost"
	// LimitCostCap holds the next turn of an agent whose lifetime cost reached its cap.
	LimitCostCap = "cost_cap"
	// LimitBudget holds the next turn of an agent that used up its budget.
	LimitBudget = "budget"
)

// Limit measures: what a TurnLimit's Limit and Used count.
const (
	LimitMeasureMinutes = "minutes"
	LimitMeasureUSD     = "usd"
	LimitMeasureTurns   = "turns"
	LimitMeasureTokens  = "tokens"
)

// TurnLimit describes a limit an agent reached or approaches; clients render it in their language.
type TurnLimit struct {
	// StopID identifies the stop on AgentLimits.Stop; it is empty on a warning notice.
	StopID  string  `json:"stopId,omitempty"`
	Kind    string  `json:"kind"`
	Measure string  `json:"measure"`
	Limit   float64 `json:"limit"`
	Used    float64 `json:"used"`
	// TurnID is the turn that was stopped or warned; empty when a held turn never started.
	TurnID string `json:"turnId,omitempty"`
}

// Holds reports whether the stop holds the agent's next turn until the limit is raised (a cost cap or budget), rather than ending one turn.
func (l *TurnLimit) Holds() bool {
	return l != nil && (l.Kind == LimitCostCap || l.Kind == LimitBudget)
}

// ChildBudget is what an agent may spend over its life: turns, input and output tokens, and cost. A zero limit is no limit. Lead agents give one to the agents they create; the daemon's child_agent_default_budget applies when they do not.
type ChildBudget struct {
	Turns   int     `json:"turns,omitempty" yaml:"turns,omitempty"`
	Tokens  int     `json:"tokens,omitempty" yaml:"tokens,omitempty"`
	CostUSD float64 `json:"costUsd,omitempty" yaml:"cost_usd,omitempty"`
	// TurnsUsed counts the turns started under the budget, TokensUsed and CostUsedUSD what they used.
	TurnsUsed   int     `json:"turnsUsed,omitempty" yaml:"-"`
	TokensUsed  int     `json:"tokensUsed,omitempty" yaml:"-"`
	CostUsedUSD float64 `json:"costUsedUsd,omitempty" yaml:"-"`
}

// Left is what remains of the limit, never below zero.
func (l TurnLimit) Left() float64 {
	return math.Max(l.Limit-l.Used, 0)
}

// Text describes the limit in English, for the daemon's timeline text, logs and the CLI: a warning notice when StopID is empty, else the stop.
func (l TurnLimit) Text() string {
	amount := func(v float64) string {
		switch l.Measure {
		case LimitMeasureUSD:
			return fmt.Sprintf("$%.2f", v)
		case LimitMeasureMinutes:
			return fmt.Sprintf("%d min", int(math.Round(v)))
		}
		n := int(math.Round(v))
		if n == 1 {
			return "1 " + strings.TrimSuffix(l.Measure, "s")
		}
		return fmt.Sprintf("%d %s", n, l.Measure)
	}
	if l.StopID == "" {
		if l.Kind == LimitTurnTime {
			return fmt.Sprintf("Turn time limit: %d of %d minutes left", int(math.Round(l.Left())), int(math.Round(l.Limit)))
		}
		return fmt.Sprintf("Turn cost limit: %s of %s left", amount(l.Left()), amount(l.Limit))
	}
	switch l.Kind {
	case LimitTurnTime:
		return fmt.Sprintf("Turn time limit reached (%s) — turn stopped", amount(l.Limit))
	case LimitTurnCost:
		return fmt.Sprintf("Turn cost limit reached (%s) — turn stopped", amount(l.Limit))
	case LimitCostCap:
		return "Cost cap reached: " + amount(l.Limit)
	}
	return "Budget used up: " + amount(l.Limit)
}

// IsZero reports whether the budget sets no limit.
func (b ChildBudget) IsZero() bool {
	return b.Turns == 0 && b.Tokens == 0 && b.CostUSD == 0
}

// Exhausted returns the measure the budget ran out of first (turns, tokens, then cost), or "" while every limit has room.
func (b ChildBudget) Exhausted() string {
	switch {
	case b.Turns > 0 && b.TurnsUsed >= b.Turns:
		return LimitMeasureTurns
	case b.Tokens > 0 && b.TokensUsed >= b.Tokens:
		return LimitMeasureTokens
	case b.CostUSD > 0 && b.CostUsedUSD >= b.CostUSD:
		return LimitMeasureUSD
	}
	return ""
}

// Low reports whether any limit is at least LimitWarnPercent used.
func (b ChildBudget) Low() bool {
	return NearLimit(float64(b.TurnsUsed), float64(b.Turns)) || NearLimit(float64(b.TokensUsed), float64(b.Tokens)) || NearLimit(b.CostUsedUSD, b.CostUSD)
}

// LimitOf returns the limit and use of one measure.
func (b ChildBudget) LimitOf(measure string) (limit, used float64) {
	switch measure {
	case LimitMeasureTurns:
		return float64(b.Turns), float64(b.TurnsUsed)
	case LimitMeasureTokens:
		return float64(b.Tokens), float64(b.TokensUsed)
	case LimitMeasureUSD:
		return b.CostUSD, b.CostUsedUSD
	}
	return 0, 0
}

// Validate rejects negative or non-finite limits.
func (b ChildBudget) Validate() error {
	if b.Turns < 0 || b.Tokens < 0 {
		return errors.New("budget turns and tokens must not be negative")
	}
	return validateUSD("budget cost", b.CostUSD)
}

// NearLimit reports whether used is at least LimitWarnPercent of a set limit.
func NearLimit(used, limit float64) bool {
	return limit > 0 && used*100 >= limit*LimitWarnPercent
}

// AgentLimits holds an agent's own limits, which override the daemon's (a nil field inherits it and 0 turns the limit off for the agent), its budget, the cost Kaji counted for it, and the stop it is in.
type AgentLimits struct {
	TurnMaxMinutes *int         `json:"turnMaxMinutes,omitempty"`
	TurnMaxCostUSD *float64     `json:"turnMaxCostUsd,omitempty"`
	MaxCostUSD     *float64     `json:"maxCostUsd,omitempty"`
	Budget         *ChildBudget `json:"budget,omitempty"`
	// CostUsedUSD is the agent's lifetime cost, summed from the turns whose provider reported cost.
	CostUsedUSD float64 `json:"costUsedUsd,omitempty"`
	// Stop is the limit that stopped the agent's last turn or holds its next one; it clears when a turn starts.
	Stop *TurnLimit `json:"stop,omitempty"`
}

// TurnMinutes is the agent's effective per-turn wall-time limit in minutes; 0 is none.
func (l *AgentLimits) TurnMinutes(cfg DaemonConfig) int {
	if l != nil && l.TurnMaxMinutes != nil {
		return *l.TurnMaxMinutes
	}
	return cfg.TurnMaxMinutes
}

// TurnCost is the agent's effective per-turn cost limit in USD; 0 is none.
func (l *AgentLimits) TurnCost(cfg DaemonConfig) float64 {
	if l != nil && l.TurnMaxCostUSD != nil {
		return *l.TurnMaxCostUSD
	}
	return cfg.TurnMaxCostUSD
}

// MaxCost is the agent's effective lifetime cost cap in USD; 0 is none.
func (l *AgentLimits) MaxCost(cfg DaemonConfig) float64 {
	if l != nil && l.MaxCostUSD != nil {
		return *l.MaxCostUSD
	}
	return cfg.AgentMaxCostUSD
}

// Held returns the limit that keeps the agent from starting another turn, or nil: the lifetime cost cap, then the budget.
func (l *AgentLimits) Held(cfg DaemonConfig) *TurnLimit {
	if l == nil {
		return nil
	}
	if capUSD := l.MaxCost(cfg); capUSD > 0 && l.CostUsedUSD >= capUSD {
		return &TurnLimit{Kind: LimitCostCap, Measure: LimitMeasureUSD, Limit: capUSD, Used: l.CostUsedUSD}
	}
	if l.Budget != nil {
		if measure := l.Budget.Exhausted(); measure != "" {
			limit, used := l.Budget.LimitOf(measure)
			return &TurnLimit{Kind: LimitBudget, Measure: measure, Limit: limit, Used: used}
		}
	}
	return nil
}

// ValidateTurnMaxMinutes checks a per-turn wall-time limit; 0 turns it off.
func ValidateTurnMaxMinutes(minutes int) error {
	if minutes < 0 || minutes > MaxTurnMaxMinutes {
		return fmt.Errorf("turn max minutes must be between 0 and %d, got %d", MaxTurnMaxMinutes, minutes)
	}
	return nil
}

func validateUSD(name string, v float64) error {
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("%s must be a non-negative amount in USD, got %v", name, v)
	}
	return nil
}

// ValidateLimitSettings checks the daemon's turn_max_minutes, turn_max_cost_usd, agent_max_cost_usd and child_agent_default_budget.
func ValidateLimitSettings(cfg DaemonConfig) error {
	if err := ValidateTurnMaxMinutes(cfg.TurnMaxMinutes); err != nil {
		return err
	}
	if err := validateUSD("turn max cost", cfg.TurnMaxCostUSD); err != nil {
		return err
	}
	if err := validateUSD("agent max cost", cfg.AgentMaxCostUSD); err != nil {
		return err
	}
	return cfg.ChildAgentDefaultBudget.Validate()
}

// AgentLimitsSetRequest changes an agent's own limits. Each set field overrides the daemon's limit for the agent (0 turns it off); Inherit first drops the agent's time and cost overrides; Budget replaces the budget's limits and keeps what was used, and a budget without limits removes it. StopID names the stop a limit card acts on: the stopped work continues once the change lifts it. ContinueOnce lets the agent run one more turn past the stop StopID names.
type AgentLimitsSetRequest struct {
	AgentID        string       `json:"agentId"`
	Inherit        bool         `json:"inherit,omitempty"`
	TurnMaxMinutes *int         `json:"turnMaxMinutes,omitempty"`
	TurnMaxCostUSD *float64     `json:"turnMaxCostUsd,omitempty"`
	MaxCostUSD     *float64     `json:"maxCostUsd,omitempty"`
	Budget         *ChildBudget `json:"budget,omitempty"`
	StopID         string       `json:"stopId,omitempty"`
	ContinueOnce   bool         `json:"continueOnce,omitempty"`
}

// Validate rejects out-of-range limits.
func (r AgentLimitsSetRequest) Validate() error {
	if r.TurnMaxMinutes != nil {
		if err := ValidateTurnMaxMinutes(*r.TurnMaxMinutes); err != nil {
			return err
		}
	}
	if r.TurnMaxCostUSD != nil {
		if err := validateUSD("turn max cost", *r.TurnMaxCostUSD); err != nil {
			return err
		}
	}
	if r.MaxCostUSD != nil {
		if err := validateUSD("max cost", *r.MaxCostUSD); err != nil {
			return err
		}
	}
	if r.Budget != nil {
		return r.Budget.Validate()
	}
	return nil
}

// AgentLimitsSetResponse returns the agent after the change.
type AgentLimitsSetResponse struct {
	Agent AgentSnapshot `json:"agent"`
}
