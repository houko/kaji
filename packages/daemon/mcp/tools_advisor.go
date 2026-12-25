//go:build !js

package mcp

import (
	"context"
	"fmt"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type askAdvisorInput struct {
	Question string `json:"question" jsonschema:"What you want advice on: the decision, plan or problem, what you lean towards, and what you already tried or ruled out. The advisor gets your conversation with it and can read the files"`
}

// registerAdvisorTools adds ask_advisor for agents. Advisors themselves do not get it, so advice never nests.
func (s *Server) registerAdvisorTools(c *catalog) {
	caller, ok := s.agents.Get(c.caller)
	if !ok || agent.IsAdvisor(caller) {
		return
	}
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "ask_advisor",
		Description: "Ask a stronger model for advice on your current work: a second opinion on a decision, a check of your plan before you build something costly to undo, or a way out when the same problem has beaten you twice. The advisor reads your conversation and the code but changes nothing, and it remembers your earlier questions. Returns at once; the advice arrives as a message. You stay responsible for the decision",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in askAdvisorInput) (*sdkmcp.CallToolResult, any, error) {
		res, err := s.agents.AskAdvisor(c.caller, in.Question)
		if err != nil {
			return nil, nil, err
		}
		out := map[string]any{
			"advisor":   summarize(res.Advisor),
			"continued": res.Continued,
			"guidance":  "End your turn now unless you have work that does not depend on the advice; it arrives as a message. Do not poll.",
		}
		if res.UnreadyProvider != "" {
			out["warning"] = fmt.Sprintf("The Advisor profile runs on %s, which is not ready on this host, so this advisor runs your own model. The user can choose another model in the Advisor profile.", res.UnreadyProvider)
		}
		return jsonTextResult(out), nil, nil
	})
}
