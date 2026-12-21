//go:build !js

package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/review"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type runReviewInput struct {
	AgentID string   `json:"agentId,omitempty" jsonschema:"Agent whose changes to review, such as one of your children; from an agent, omission means yourself"`
	Scope   string   `json:"scope,omitempty" jsonschema:"Changes to review: branch (default: everything since the base branch, uncommitted included), working_tree (uncommitted only) or turn:<turnId>"`
	Checks  []string `json:"checks,omitempty" jsonschema:"Names of the repository's review checks to apply; omission applies every check that covers the changed files"`
	Focus   string   `json:"focus,omitempty" jsonschema:"Extra guidance for the reviewer"`
}

type addReviewNoteInput struct {
	ReviewID  string `json:"reviewId,omitempty" jsonschema:"Review to write to; a reviewer agent may omit it for its own review"`
	Path      string `json:"path" jsonschema:"File path relative to the repository root"`
	StartLine int    `json:"startLine" jsonschema:"First line of the finding, 1-based, on the given side of the diff"`
	EndLine   int    `json:"endLine,omitempty" jsonschema:"Last line of the finding, 1-based; omission means startLine"`
	Side      string `json:"side,omitempty" jsonschema:"new (default: the changed file as it is now) or old (removed lines)"`
	Body      string `json:"body" jsonschema:"What is wrong, why it matters and how to fix it"`
	Severity  string `json:"severity,omitempty" jsonschema:"info, warning or error; omission takes the check's severity"`
	Check     string `json:"check,omitempty" jsonschema:"Name of the check the finding belongs to"`
}

type finishReviewInput struct {
	ReviewID string `json:"reviewId,omitempty" jsonschema:"Review to finish; a reviewer agent may omit it for its own review"`
	Summary  string `json:"summary" jsonschema:"A few sentences on what you reviewed and found"`
	Verdict  string `json:"verdict" jsonschema:"pass, or changes_requested when a finding must be addressed"`
}

// registerReviewTools adds run_review, which starts a separate reviewer agent on an agent's changes, and the reviewer's own add_review_note and finish_review. The reviewer tools are listed to reviewer agents and to clients outside any agent, which name the review.
func (s *Server) registerReviewTools(c *catalog) {
	runner := s.deps.Reviews
	if runner == nil {
		return
	}
	g := protocol.KajiToolGroupOrchestration
	addTool(c, g, &sdkmcp.Tool{
		Name:        "run_review",
		Description: "Start a code review of an agent's changes by a separate reviewer agent that applies the repository's review checks (.agents/checks, .kaji/checks, kaji.yaml) and leaves line-anchored review notes. The reviewed agent is not interrupted; a request for an agent already under review joins that review. Returns the review run",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in runReviewInput) (*sdkmcp.CallToolResult, any, error) {
		agentID := strings.TrimSpace(in.AgentID)
		if agentID == "" {
			if c.caller == "" {
				return nil, nil, fmt.Errorf("agentId is required: %w", errCallerOnly)
			}
			agentID = c.caller
		}
		// The findings may later be sent to the reviewed agent, so a client may only request reviews of agents it could drive.
		if err := c.checkAgentMode(s.agents, agentID); err != nil {
			return nil, nil, err
		}
		res, err := runner.Request(ctx, protocol.ReviewRunRequest{AgentID: agentID, Scope: protocol.ReviewScope(strings.TrimSpace(in.Scope)), Checks: in.Checks, Focus: in.Focus}, review.RequestOptions{ClampMode: c.clampMode})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	if c.caller != "" {
		if snap, ok := s.agents.Get(c.caller); !ok || !protocol.IsReviewAgent(snap) {
			return
		}
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "add_review_note",
		Description: "Record one review finding as a review note on the reviewed agent's diff, anchored to the lines it is about. Call it once per problem",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in addReviewNoteInput) (*sdkmcp.CallToolResult, any, error) {
		note, run, err := runner.AddNote(ctx, review.NoteInput{
			ReviewID:  strings.TrimSpace(in.ReviewID),
			Caller:    c.caller,
			Path:      in.Path,
			StartLine: in.StartLine,
			EndLine:   in.EndLine,
			Side:      protocol.ReviewNoteSide(strings.ToLower(strings.TrimSpace(in.Side))),
			Body:      in.Body,
			Severity:  in.Severity,
			Check:     in.Check,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"noteId": note.ID, "severity": note.Severity, "findings": run.Findings.Total}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "finish_review",
		Description: "End the review with a summary and a verdict (pass or changes_requested) once every finding is recorded with add_review_note",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in finishReviewInput) (*sdkmcp.CallToolResult, any, error) {
		verdict := protocol.ReviewVerdict(strings.ToLower(strings.TrimSpace(in.Verdict)))
		if verdict == "" {
			return nil, nil, errors.New("verdict is required")
		}
		run, err := runner.Finish(strings.TrimSpace(in.ReviewID), c.caller, in.Summary, verdict)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"reviewId": run.ID, "verdict": run.Verdict, "findings": run.Findings.Total}), nil, nil
	})
}
