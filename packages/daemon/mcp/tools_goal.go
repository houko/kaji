//go:build !js

package mcp

import (
	"context"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type setAgentGoalInput struct {
	AgentID         string `json:"agentId,omitempty" jsonschema:"Agent to drive; from an agent, omission means yourself"`
	Action          string `json:"action,omitempty" jsonschema:"set (default), pause, resume or clear"`
	Objective       string `json:"objective,omitempty" jsonschema:"For set: the objective to keep working toward until it is verifiably done"`
	MaxTurns        int    `json:"maxTurns,omitempty" jsonschema:"For set: stop after this many goal turns (0 or omitted: no limit)"`
	BudgetTokens    int    `json:"budgetTokens,omitempty" jsonschema:"For set: stop once the goal turns used this many input and output tokens (0 or omitted: no limit)"`
	NoProgressLimit int    `json:"noProgressLimit,omitempty" jsonschema:"For set: pause after this many consecutive goal turns without a tool call or verdict (0 or omitted: no limit)"`
}

// registerGoalTools adds set_agent_goal, which drives an existing agent toward an objective in goal mode.
func (s *Server) registerGoalTools(c *catalog) {
	am := s.agents
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "set_agent_goal",
		Description: "Give an existing agent a goal: Kaji keeps sending it goal turns, each ending with a verdict, until it reports the goal verifiably complete or blocked, or a turn, token or no-progress limit stops it. Also pauses, resumes or clears the goal. The goal shows in the agent's status as goal",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in setAgentGoalInput) (*sdkmcp.CallToolResult, any, error) {
		agentID := strings.TrimSpace(in.AgentID)
		if agentID == "" {
			if c.caller == "" {
				return nil, nil, fmt.Errorf("agentId is required: %w", errCallerOnly)
			}
			agentID = c.caller
		}
		var (
			ag  protocol.AgentSnapshot
			err error
		)
		action := strings.ToLower(strings.TrimSpace(in.Action))
		if action == "" || action == "set" || action == "resume" {
			// A goal sends the agent prompts, so a supervised client cannot drive an approval-skipping agent this way either.
			if err := c.checkAgentMode(am, agentID); err != nil {
				return nil, nil, err
			}
		}
		switch action {
		case "", "set":
			ag, err = am.SetGoal(protocol.AgentGoalSetRequest{AgentID: agentID, Objective: in.Objective, MaxTurns: in.MaxTurns, BudgetTokens: in.BudgetTokens, NoProgressLimit: in.NoProgressLimit})
		case "pause", "resume":
			paused := action == "pause"
			ag, err = am.UpdateGoal(protocol.AgentGoalUpdateRequest{AgentID: agentID, Paused: &paused})
		case "clear":
			ag, err = am.ClearGoal(agentID)
		default:
			return nil, nil, fmt.Errorf("unknown action %q (want set, pause, resume or clear)", in.Action)
		}
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(summarize(ag)), nil, nil
	})
}
