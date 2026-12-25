//go:build !js

package mcp

import (
	"context"
	"fmt"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type askAdvisorInput struct {
	Question string   `json:"question" jsonschema:"What you want advice on: the decision, plan or problem, the options you see and what you already tried or ruled out. The advisor gets your conversation with it and can read the files"`
	Advisors []string `json:"advisors,omitempty" jsonschema:"Session profiles to ask, by name or ID. Omitted: Advisor (Claude). Name several to compare models, such as Advisor, GPT Advisor and Gemini Advisor; any other profile from list_profiles works too"`
}

type askedAdvisor struct {
	Profile   string `json:"profile"`
	SessionID string `json:"sessionId"`
	Provider  string `json:"provider"`
	Model     string `json:"model,omitempty"`
	Continued bool   `json:"continued,omitempty"`
	Warning   string `json:"warning,omitempty"`
}

// registerAdvisorTools adds ask_advisor for sessions. Advisors themselves do not get it, so advice never nests.
func (s *Server) registerAdvisorTools(c *catalog) {
	caller, ok := s.sessions.Get(c.caller)
	if !ok || session.IsAdvisor(caller) {
		return
	}
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "ask_advisor",
		Description: "Ask a stronger model for advice when you cannot decide: a choice between approaches, a check of your plan before you build something costly to undo, or a way out when the same problem has beaten you twice. For a decision that matters and is contested, name several advisors to get independent opinions of different models (Claude, GPT, Gemini) in one message; each one costs a run of its own, so one is enough otherwise. Advisors read your conversation and the code but change nothing, and remember your earlier questions. Returns at once; the advice arrives as a message. You stay responsible for the decision",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in askAdvisorInput) (*sdkmcp.CallToolResult, any, error) {
		asked, skipped, err := s.sessions.AskAdvisors(c.caller, in.Question, in.Advisors)
		if err != nil {
			return nil, nil, err
		}
		list := make([]askedAdvisor, len(asked))
		for i, a := range asked {
			list[i] = askedAdvisor{Profile: a.Advisor.ProfileName, SessionID: a.Advisor.ID, Provider: a.Advisor.Provider, Model: a.Advisor.Model, Continued: a.Continued}
			if a.UnreadyProvider != "" {
				list[i].Warning = fmt.Sprintf("Its provider %s is not ready on this host, so it runs your own model. The user can choose another model in the profile.", a.UnreadyProvider)
			}
		}
		guidance := "End your turn now unless you have work that does not depend on the advice; it arrives as a message. Do not poll."
		if len(asked) > 1 {
			guidance = "End your turn now unless you have work that does not depend on the advice; one message brings every answer. Do not poll. The advisors do not see each other's answers. Compare them by their reasons, not by votes: note where they agree, check what they disagree on against the code, then decide and tell the user which advice you followed and why."
		}
		out := map[string]any{"asked": list, "guidance": guidance}
		if len(skipped) > 0 {
			out["skipped"] = skipped
		}
		return jsonTextResult(out), nil, nil
	})
}
