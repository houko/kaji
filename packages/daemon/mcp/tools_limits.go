//go:build !js

package mcp

import (
	"context"
	"errors"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// budgetInput is the budget a lead session gives a subagent.
type budgetInput struct {
	Turns   int     `json:"turns,omitempty" jsonschema:"Turns the session may take (0 or omitted: no limit)"`
	Tokens  int     `json:"tokens,omitempty" jsonschema:"Input and output tokens its turns may use (0 or omitted: no limit)"`
	CostUSD float64 `json:"costUsd,omitempty" jsonschema:"Cost in USD its turns may report (0 or omitted: no limit); providers that report no cost are not limited by it"`
}

func (b *budgetInput) budget() *protocol.ChildBudget {
	if b == nil {
		return nil
	}
	return &protocol.ChildBudget{Turns: b.Turns, Tokens: b.Tokens, CostUSD: b.CostUSD}
}

type setSessionLimitsInput struct {
	SessionID      string       `json:"sessionId" jsonschema:"A session you created, directly or through your subagents"`
	TurnMaxMinutes *int         `json:"turnMaxMinutes,omitempty" jsonschema:"Stop each of its turns after this many minutes (0: no limit; omitted: unchanged)"`
	TurnMaxCostUSD *float64     `json:"turnMaxCostUsd,omitempty" jsonschema:"Stop each of its turns once it cost this many USD (0: no limit; omitted: unchanged)"`
	MaxCostUSD     *float64     `json:"maxCostUsd,omitempty" jsonschema:"Hold its next turn once its total cost reaches this many USD (0: no limit; omitted: unchanged)"`
	Budget         *budgetInput `json:"budget,omitempty" jsonschema:"Replace its budget; what it already used still counts, and all zeros remove the budget"`
	Inherit        bool         `json:"inherit,omitempty" jsonschema:"Drop its own time and cost limits first, so the daemon's apply again"`
}

// registerLimitTools adds set_session_limits, with which a lead session sets the turn limits, cost cap and budget of the sessions it created. A session never changes its own limits or those of its ancestors, so it cannot lift the budget it was given; only the user's clients can.
func (s *Server) registerLimitTools(c *catalog) {
	if c.caller == "" {
		return
	}
	am := s.sessions
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "set_session_limits",
		Description: "Set the turn time limit, turn cost limit, total cost cap or budget of a session you created (directly or through your subagents). Raising the cap or budget of a session that stopped for it lets its queued messages run. You cannot change your own limits.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in setSessionLimitsInput) (*sdkmcp.CallToolResult, any, error) {
		sessionID := strings.TrimSpace(in.SessionID)
		if sessionID == "" {
			return nil, nil, errors.New("sessionId is required")
		}
		ag, err := am.SetLimits(protocol.SessionLimitsSetRequest{
			SessionID:      sessionID,
			Inherit:        in.Inherit,
			TurnMaxMinutes: in.TurnMaxMinutes,
			TurnMaxCostUSD: in.TurnMaxCostUSD,
			MaxCostUSD:     in.MaxCostUSD,
			Budget:         in.Budget.budget(),
		}, c.caller)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(summarize(ag)), nil, nil
	})
}
