//go:build !js

package mcp

import (
	"context"
	"errors"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Session pull request, CI and issue tools, ported from T3 Code's pull request and issue toolkits (apps/server/src/mcp/toolkits/pullRequests/tools.ts, issues/tools.ts). They run through the daemon's forge layer (GitHub via gh, GitLab via glab, Gitea, Forgejo and Codeberg via tea), so sessions use the daemon host's forge sign-in instead of authenticating the CLIs themselves. Approving and merging take the head commit the session read and are refused when the head moved since.

type forgeTarget struct {
	Cwd    string `json:"cwd,omitempty" jsonschema:"Checkout of the repository; defaults to your own working directory"`
	Number int    `json:"number,omitempty" jsonschema:"Pull or merge request number; omit for the current branch's"`
}

type pullRequestReadInput struct {
	forgeTarget
	IncludeResolved bool `json:"includeResolved,omitempty" jsonschema:"Also list resolved review threads"`
}

type pullRequestCreateInput struct {
	Cwd   string `json:"cwd,omitempty" jsonschema:"Checkout whose current branch is opened; defaults to your own working directory. Push the branch first"`
	Title string `json:"title" jsonschema:"Title"`
	Body  string `json:"body,omitempty" jsonschema:"Description; omit to start from the repository's pull request template"`
	Base  string `json:"base,omitempty" jsonschema:"Base branch; defaults to the repository's default branch"`
	Draft bool   `json:"draft,omitempty" jsonschema:"Open as a draft"`
}

type pullRequestUpdateInput struct {
	forgeTarget
	Title string  `json:"title,omitempty" jsonschema:"New title"`
	Body  *string `json:"body,omitempty" jsonschema:"New description"`
	Base  string  `json:"base,omitempty" jsonschema:"New base branch"`
	State string  `json:"state,omitempty" jsonschema:"closed to close it, open to reopen it"`
}

type pullRequestRespondInput struct {
	forgeTarget
	ReviewThreadID string `json:"reviewThreadId,omitempty" jsonschema:"Review thread id from pull_request_read; omit to comment on the pull request itself"`
	Body           string `json:"body,omitempty" jsonschema:"Reply or comment text"`
	Resolved       *bool  `json:"resolved,omitempty" jsonschema:"With reviewThreadId: true resolves the thread, false reopens it"`
}

type pullRequestRespondResult struct {
	Number   int   `json:"number"`
	Replied  bool  `json:"replied"`
	Resolved *bool `json:"resolved"`
}

type pullRequestReviewInput struct {
	forgeTarget
	Verdict         string                          `json:"verdict" jsonschema:"approve, request_changes or comment"`
	ExpectedHeadSha string                          `json:"expectedHeadSha,omitempty" jsonschema:"headSha from pull_request_read; required to approve. The review is refused if the head moved from it"`
	Body            string                          `json:"body,omitempty" jsonschema:"Review summary; required to request changes"`
	Comments        []protocol.ForgePRReviewComment `json:"comments,omitempty" jsonschema:"Line comments on the new side of the diff (path, line, optional startLine for a range, body)"`
}

type pullRequestMergeInput struct {
	forgeTarget
	ExpectedHeadSha string `json:"expectedHeadSha" jsonschema:"headSha from pull_request_read; the merge is refused if the head moved from it"`
	Method          string `json:"method,omitempty" jsonschema:"squash (default), merge or rebase"`
}

type pullRequestMergeResult struct {
	Number  int    `json:"number"`
	Merged  bool   `json:"merged"`
	HeadSha string `json:"headSha"`
}

type ciLogsInput struct {
	forgeTarget
	Check     string `json:"check,omitempty" jsonschema:"Name of one check to read; omit for every failing check"`
	TailLines int    `json:"tailLines,omitempty" jsonschema:"Trailing log lines per check, 1 to 2000 (default 200)"`
}

type issueCommentInput struct {
	Cwd    string `json:"cwd,omitempty" jsonschema:"Checkout of the repository; defaults to your own working directory"`
	Number int    `json:"number" jsonschema:"Issue number"`
	Body   string `json:"body" jsonschema:"Comment text"`
}

type issueStateInput struct {
	Cwd    string `json:"cwd,omitempty" jsonschema:"Checkout of the repository; defaults to your own working directory"`
	Number int    `json:"number" jsonschema:"Issue number"`
	State  string `json:"state" jsonschema:"closed to close the issue, open to reopen it"`
}

// reviewVerdicts maps the tool's verdicts onto review events.
var reviewVerdicts = map[string]string{
	"approve":         protocol.PRReviewApprove,
	"request_changes": protocol.PRReviewRequestChanges,
	"comment":         protocol.PRReviewComment,
}

// forgeCwd resolves the checkout a forge tool acts on: the explicit cwd, else the calling session's working directory.
func (s *Server) forgeCwd(c *catalog, cwd string) (string, error) {
	if cwd = strings.TrimSpace(cwd); cwd != "" {
		return cwd, nil
	}
	if snap, ok := s.callerSnapshot(c); ok && snap.Cwd != "" {
		return snap.Cwd, nil
	}
	return "", errors.New("cwd is required")
}

func (s *Server) registerForgeTools(c *catalog) {
	const g = protocol.KajiToolGroupPullRequests

	addTool(c, g, &sdkmcp.Tool{
		Name:        "pull_request_read",
		Description: "Read a pull or merge request: state, headSha, mergeability, CI checks and unresolved review threads (with the ids pull_request_respond takes)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in pullRequestReadInput) (*sdkmcp.CallToolResult, any, error) {
		cwd, err := s.forgeCwd(c, in.Cwd)
		if err != nil {
			return nil, nil, err
		}
		detail, err := s.git.ReadChangeRequestDetail(ctx, cwd, in.Number, in.IncludeResolved)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(detail), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "pull_request_create",
		Description: "Open a pull or merge request for the checkout's current branch, which must already be pushed",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in pullRequestCreateInput) (*sdkmcp.CallToolResult, any, error) {
		cwd, err := s.forgeCwd(c, in.Cwd)
		if err != nil {
			return nil, nil, err
		}
		title := strings.TrimSpace(in.Title)
		if title == "" {
			return nil, nil, errors.New("title is required")
		}
		pr, err := s.git.CreateChangeRequest(ctx, cwd, title, in.Body, strings.TrimSpace(in.Base), in.Draft)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(pr), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "pull_request_update",
		Description: "Edit a pull or merge request's title, description or base branch, or close or reopen it",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in pullRequestUpdateInput) (*sdkmcp.CallToolResult, any, error) {
		cwd, err := s.forgeCwd(c, in.Cwd)
		if err != nil {
			return nil, nil, err
		}
		pr, err := s.git.UpdateChangeRequest(ctx, protocol.ChangeRequestUpdateRequest{Cwd: cwd, Number: in.Number, Title: in.Title, Body: in.Body, Base: in.Base, State: in.State})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(pr), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "pull_request_respond",
		Description: "Reply to, resolve or reopen a review thread; without reviewThreadId, comment on the pull or merge request",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in pullRequestRespondInput) (*sdkmcp.CallToolResult, any, error) {
		cwd, err := s.forgeCwd(c, in.Cwd)
		if err != nil {
			return nil, nil, err
		}
		body := strings.TrimSpace(in.Body)
		threadID := strings.TrimSpace(in.ReviewThreadID)
		res := pullRequestRespondResult{Number: in.Number}
		if threadID == "" {
			if in.Resolved != nil {
				return nil, nil, errors.New("resolved needs a reviewThreadId")
			}
			if err := s.git.CommentOnForgeItem(ctx, protocol.ForgeCommentRequest{Cwd: cwd, Kind: protocol.ForgeItemChangeRequest, Number: in.Number, Body: body}); err != nil {
				return nil, nil, err
			}
			res.Replied = true
			return jsonTextResult(res), nil, nil
		}
		if body == "" && in.Resolved == nil {
			return nil, nil, errors.New("pass a body to reply, resolved to resolve or reopen, or both")
		}
		if body != "" {
			if err := s.git.ReplyToChangeRequestThread(ctx, protocol.ForgePRThreadReplyRequest{Cwd: cwd, Number: in.Number, ThreadID: threadID, Body: body}); err != nil {
				return nil, nil, err
			}
			res.Replied = true
		}
		if in.Resolved != nil {
			if err := s.git.SetChangeRequestThreadResolved(ctx, protocol.ForgePRThreadResolveRequest{Cwd: cwd, Number: in.Number, ThreadID: threadID, Resolved: *in.Resolved}); err != nil {
				return nil, nil, err
			}
			res.Resolved = in.Resolved
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "pull_request_review",
		Description: "Submit a review: approve, request_changes or comment, with optional line comments. Approving needs expectedHeadSha (headSha from pull_request_read) and is refused if the head moved from it",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in pullRequestReviewInput) (*sdkmcp.CallToolResult, any, error) {
		cwd, err := s.forgeCwd(c, in.Cwd)
		if err != nil {
			return nil, nil, err
		}
		event, ok := reviewVerdicts[strings.ToLower(strings.TrimSpace(in.Verdict))]
		if !ok {
			return nil, nil, errors.New("verdict must be approve, request_changes or comment")
		}
		if event == protocol.PRReviewApprove && strings.TrimSpace(in.ExpectedHeadSha) == "" {
			return nil, nil, errors.New("approving needs expectedHeadSha: read the pull request with pull_request_read and pass its headSha")
		}
		if err := s.git.SubmitChangeRequestReview(ctx, protocol.ForgePRReviewRequest{Cwd: cwd, Number: in.Number, Event: event, Body: in.Body, Comments: in.Comments, ExpectedHeadSHA: in.ExpectedHeadSha}); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"number": in.Number, "submitted": true, "verdict": strings.ToLower(in.Verdict)}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "pull_request_merge",
		Description: "Merge a pull or merge request. Needs expectedHeadSha (headSha from pull_request_read) and is refused if the head moved from it",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in pullRequestMergeInput) (*sdkmcp.CallToolResult, any, error) {
		cwd, err := s.forgeCwd(c, in.Cwd)
		if err != nil {
			return nil, nil, err
		}
		head := strings.TrimSpace(in.ExpectedHeadSha)
		if head == "" {
			return nil, nil, errors.New("expectedHeadSha is required: read the pull request with pull_request_read and pass its headSha")
		}
		if err := s.git.MergeChangeRequest(ctx, cwd, in.Number, in.Method, head); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(pullRequestMergeResult{Number: in.Number, Merged: true, HeadSha: head}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "ci_logs",
		Description: "Read the tail of a pull or merge request's failing CI check logs, or of one named check",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in ciLogsInput) (*sdkmcp.CallToolResult, any, error) {
		cwd, err := s.forgeCwd(c, in.Cwd)
		if err != nil {
			return nil, nil, err
		}
		if in.TailLines < 0 || in.TailLines > protocol.MaxCILogTailLines {
			return nil, nil, errors.New("tailLines must be between 1 and 2000")
		}
		logs, err := s.git.ChangeRequestCILogs(ctx, protocol.CILogsRequest{Cwd: cwd, Number: in.Number, Check: in.Check, TailLines: in.TailLines})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(logs), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "comment_on_issue",
		Description: "Comment on an issue of the repository's forge",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in issueCommentInput) (*sdkmcp.CallToolResult, any, error) {
		cwd, err := s.forgeCwd(c, in.Cwd)
		if err != nil {
			return nil, nil, err
		}
		if err := s.git.CommentOnForgeItem(ctx, protocol.ForgeCommentRequest{Cwd: cwd, Kind: protocol.ForgeItemIssue, Number: in.Number, Body: in.Body}); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"number": in.Number, "commented": true}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "set_issue_state",
		Description: "Close or reopen an issue of the repository's forge",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in issueStateInput) (*sdkmcp.CallToolResult, any, error) {
		cwd, err := s.forgeCwd(c, in.Cwd)
		if err != nil {
			return nil, nil, err
		}
		issue, err := s.git.SetForgeIssueState(ctx, protocol.ForgeIssueStateRequest{Cwd: cwd, Number: in.Number, State: in.State})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(issue), nil, nil
	})
}
