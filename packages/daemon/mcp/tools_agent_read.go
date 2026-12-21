//go:build !js

package mcp

import (
	"context"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type readAgentInput struct {
	AgentID  string `json:"agentId" jsonschema:"The agent to read: its ID, or serverId/agentId for an agent on a connected host (the agent_id of an agent_reference)"`
	Question string `json:"question" jsonschema:"What you need to know from that conversation, as a self-contained question"`
	MaxChars int    `json:"maxChars,omitempty" jsonschema:"How much of the conversation the reader may look at per round, in characters (default 60000)"`
}

// registerAgentReadTools adds read_agent, which answers a question from another agent's conversation through a one-shot model run (see agent.Manager.ReadAgent).
func (s *Server) registerAgentReadTools(c *catalog) {
	am := s.agents
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "read_agent",
		Description: "Answer a question from another agent's conversation, archived, very long or on a connected host, without paging through it: a reader model searches the conversation for the question, answers with cited timeline sequences (citations, with excerpts) and lists findings a later message revised, reverted or contradicted (superseded). Use it for agents the user referenced; use get_agent_activity for raw entries.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in readAgentInput) (*sdkmcp.CallToolResult, any, error) {
		readReq := protocol.AgentReadRequest{AgentID: in.AgentID, Question: in.Question, MaxChars: in.MaxChars}
		if snap, ok := am.Get(c.caller); ok && c.caller != "" {
			readReq.Provider, readReq.Model = snap.Provider, snap.Model
		}
		res, err := am.ReadAgent(ctx, readReq, c.principal == nil)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
}
