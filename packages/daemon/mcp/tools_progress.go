//go:build !js

package mcp

import (
	"context"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const reportProgressTool = "report_progress"

// progressInstructions tells a session to report. It is in the instructions of the server, which clients put before the model, because a tool that nothing reminds of is hardly called.
const progressInstructions = "Whoever manages this work follows it by what you report with report_progress. Call it when you start, whenever you move to another phase or finish a step, at least every 15 minutes of longer work, as soon as you need something from a person (needs), when you open a pull request, after a test run, and before you end your turn: done when everything asked for is finished, otherwise waiting or blocked with what is missing. A session that stops without saying so is reported as stuck. Write plain, short sentences."

type reportProgressInput struct {
	Phase       string             `json:"phase,omitempty" jsonschema:"investigating, implementing, testing, waiting (for something that ends by itself, such as CI or a review), blocked (you cannot go on until somebody helps) or done (everything asked for is finished)"`
	Activity    string             `json:"activity,omitempty" jsonschema:"What you do right now, in one plain line, such as: Writing the test for the login redirect"`
	Percent     *int               `json:"percent,omitempty" jsonschema:"How much of the whole work is done, 0 to 100. Only when you know; do not guess"`
	Step        int                `json:"step,omitempty" jsonschema:"How many of the steps are done; use it with steps instead of percent when you have a plan"`
	Steps       int                `json:"steps,omitempty" jsonschema:"How many steps the work has"`
	Needs       []progressNeed     `json:"needs,omitempty" jsonschema:"Everything you need from a person now; it replaces the last list, and [] says that you need nothing any more. Left out, the list stays"`
	PullRequest string             `json:"pullRequest,omitempty" jsonschema:"URL of the pull request you opened"`
	Tests       *progressTestInput `json:"tests,omitempty" jsonschema:"Result of your last test run"`
}

type progressNeed struct {
	Kind string `json:"kind" jsonschema:"input (information), approval, credentials or decision"`
	Text string `json:"text" jsonschema:"What exactly you need and what for, so that it can be answered without reading the conversation. Never put a secret here"`
}

type progressTestInput struct {
	Passed  int    `json:"passed,omitempty"`
	Failed  int    `json:"failed,omitempty"`
	Skipped int    `json:"skipped,omitempty"`
	Summary string `json:"summary,omitempty" jsonschema:"What you ran, or what fails, in one line"`
}

// registerProgressTools adds report_progress, with which a session tells how its own work goes.
func (s *Server) registerProgressTools(c *catalog) {
	if c.caller == "" {
		return
	}
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        reportProgressTool,
		Description: "Tell whoever manages this work how yours goes: the phase, what you do now, how far you are, what you need from a person, your pull request and your test results. Send what changed; the rest stays. Report at the start, at each new phase or step, when you need something, and before you end your turn",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in reportProgressInput) (*sdkmcp.CallToolResult, any, error) {
		report := protocol.SessionProgressReport{SessionID: c.caller, Phase: in.Phase, Activity: in.Activity, Percent: in.Percent, Step: in.Step, Steps: in.Steps, PullRequest: in.PullRequest}
		if in.Needs != nil {
			report.Needs = []protocol.SessionNeed{}
			for _, n := range in.Needs {
				report.Needs = append(report.Needs, protocol.SessionNeed{Kind: n.Kind, Text: n.Text})
			}
		}
		if t := in.Tests; t != nil {
			report.Tests = &protocol.SessionTestResults{Passed: t.Passed, Failed: t.Failed, Skipped: t.Skipped, Summary: t.Summary}
		}
		snap, err := s.sessions.ReportProgress(report)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(snap.Progress), nil, nil
	})
}

// sessionInstructions are the instructions of the server for a session whose tools c holds.
func sessionInstructions(c *catalog) string {
	if c.caller == "" || !c.cfg.KajiToolGroupEnabled(protocol.KajiToolGroupOrchestration) || !c.policy.ToolEnabled(reportProgressTool) {
		return ""
	}
	return progressInstructions
}
