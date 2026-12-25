//go:build !js

package mcp

import (
	"context"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type setSessionGoalInput struct {
	SessionID       string `json:"sessionId,omitempty" jsonschema:"Session to drive; from a session, omission means yourself"`
	Action          string `json:"action,omitempty" jsonschema:"set (default), pause, resume or clear"`
	Objective       string `json:"objective,omitempty" jsonschema:"For set: the objective to keep working toward until it is verifiably done"`
	MaxTurns        int    `json:"maxTurns,omitempty" jsonschema:"For set: stop after this many goal turns (0 or omitted: no limit)"`
	BudgetTokens    int    `json:"budgetTokens,omitempty" jsonschema:"For set: stop once the goal turns used this many input and output tokens (0 or omitted: no limit)"`
	NoProgressLimit int    `json:"noProgressLimit,omitempty" jsonschema:"For set: pause after this many consecutive goal turns without a tool call or verdict (0 or omitted: no limit)"`
}

// registerGoalTools adds set_session_goal, which drives an existing session toward an objective in goal mode.
func (s *Server) registerGoalTools(c *catalog) {
	am := s.sessions
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "set_session_goal",
		Description: "Give an existing session a goal: Kaji keeps sending it goal turns, each ending with a verdict, until it reports the goal verifiably complete or blocked, or a turn, token or no-progress limit stops it. Also pauses, resumes or clears the goal. The goal shows in the session's status as goal",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in setSessionGoalInput) (*sdkmcp.CallToolResult, any, error) {
		sessionID := strings.TrimSpace(in.SessionID)
		if sessionID == "" {
			if c.caller == "" {
				return nil, nil, fmt.Errorf("sessionId is required: %w", errCallerOnly)
			}
			sessionID = c.caller
		}
		var (
			ag  protocol.SessionSnapshot
			err error
		)
		action := strings.ToLower(strings.TrimSpace(in.Action))
		if action == "" || action == "set" || action == "resume" {
			// A goal sends the session prompts, so a supervised client cannot drive an approval-skipping session this way either.
			if err := c.checkSessionMode(am, sessionID); err != nil {
				return nil, nil, err
			}
		}
		switch action {
		case "", "set":
			ag, err = am.SetGoal(protocol.SessionGoalSetRequest{SessionID: sessionID, Objective: in.Objective, MaxTurns: in.MaxTurns, BudgetTokens: in.BudgetTokens, NoProgressLimit: in.NoProgressLimit})
		case "pause", "resume":
			paused := action == "pause"
			ag, err = am.UpdateGoal(protocol.SessionGoalUpdateRequest{SessionID: sessionID, Paused: &paused})
		case "clear":
			ag, err = am.ClearGoal(sessionID)
		default:
			return nil, nil, fmt.Errorf("unknown action %q (want set, pause, resume or clear)", in.Action)
		}
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(summarize(ag)), nil, nil
	})
}
