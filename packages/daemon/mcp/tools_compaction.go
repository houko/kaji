//go:build !js

package mcp

import (
	"context"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type compactAgentInput struct {
	AgentID      string `json:"agentId,omitempty" jsonschema:"Agent whose context to compact; from an agent, omission means yourself"`
	Instructions string `json:"instructions,omitempty" jsonschema:"Optional focus for the summary, such as what it must keep (Claude Code, Pi and OMP use it)"`
}

// registerCompactionTools adds compact_agent, which compacts an agent's provider context so a long-running child keeps working within its context window.
func (s *Server) registerCompactionTools(c *catalog) {
	am := s.agents
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "compact_agent",
		Description: "Compact an agent's context: its provider summarizes the conversation natively (Claude Code, Codex, OpenCode, Pi, OMP, Muse) so the agent can keep working within its context window. A running agent compacts as soon as its current turn ends. Reports unsupported for providers that cannot compact",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in compactAgentInput) (*sdkmcp.CallToolResult, any, error) {
		agentID := strings.TrimSpace(in.AgentID)
		if agentID == "" {
			if c.caller == "" {
				return nil, nil, fmt.Errorf("agentId is required: %w", errCallerOnly)
			}
			agentID = c.caller
		}
		resp, err := am.Compact(protocol.AgentCompactRequest{AgentID: agentID, Instructions: in.Instructions})
		if err != nil {
			return nil, nil, err
		}
		if resp.Unsupported {
			return jsonTextResult(map[string]any{"agentId": agentID, "unsupported": true, "message": "The agent's provider cannot compact natively."}), nil, nil
		}
		// A busy agent holds the compaction at the head of its queue until the running turn ends.
		q := resp.Agent.QueuedMessages
		queued := len(q) > 0 && q[0].Source != nil && q[0].Source.Kind == protocol.AgentMessageKindCompaction
		return jsonTextResult(map[string]any{"agent": summarize(resp.Agent), "queued": queued}), nil, nil
	})
}
