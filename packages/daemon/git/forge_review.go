//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReviewInput is a review to submit: an event (protocol.PRReview*), a summary body and inline comments on the new side of the diff.
type ReviewInput struct {
	Event    string
	Body     string
	Comments []protocol.ForgePRReviewComment
	// HeadSHA pins the review to the head commit the reviewer read; empty reviews the current head.
	HeadSHA string
}

// unsupportedForgeWrite reports a write the forge's CLI or API cannot perform.
func unsupportedForgeWrite(forge, what string) error {
	return fmt.Errorf("%s does not support %s: %w", protocol.LookupForgeDefinition(forge).DisplayName, what, errors.ErrUnsupported)
}

// ReplyToChangeRequestThread posts a reply to a review thread of a change request in cwd's repository.
func (s *Service) ReplyToChangeRequestThread(ctx context.Context, req protocol.ForgePRThreadReplyRequest) error {
	body := strings.TrimSpace(req.Body)
	if strings.TrimSpace(req.ThreadID) == "" {
		return errors.New("review thread id is required")
	}
	if body == "" {
		return errors.New("reply text is required")
	}
	f, number, err := s.changeRequestTarget(ctx, req.Cwd, req.Number)
	if err != nil {
		return err
	}
	return f.ReplyToThread(ctx, req.Cwd, number, req.ThreadID, body)
}

// SetChangeRequestThreadResolved resolves or reopens a review thread of a change request in cwd's repository.
func (s *Service) SetChangeRequestThreadResolved(ctx context.Context, req protocol.ForgePRThreadResolveRequest) error {
	if strings.TrimSpace(req.ThreadID) == "" {
		return errors.New("review thread id is required")
	}
	f, number, err := s.changeRequestTarget(ctx, req.Cwd, req.Number)
	if err != nil {
		return err
	}
	return f.SetThreadResolved(ctx, req.Cwd, number, req.ThreadID, req.Resolved)
}

// SubmitChangeRequestReview submits a review on a change request in cwd's repository. A comment review needs a summary or inline comments, and a change request needs a summary, as GitHub requires. With ExpectedHeadSHA the review is refused when the head moved and is pinned to that commit.
func (s *Service) SubmitChangeRequestReview(ctx context.Context, req protocol.ForgePRReviewRequest) error {
	in, err := normalizeReviewInput(req)
	if err != nil {
		return err
	}
	f, number, err := s.changeRequestTarget(ctx, req.Cwd, req.Number)
	if err != nil {
		return err
	}
	if strings.TrimSpace(req.ExpectedHeadSHA) != "" {
		if in.HeadSHA, err = s.requireHead(ctx, f, req.Cwd, number, req.ExpectedHeadSHA); err != nil {
			return err
		}
	}
	return f.SubmitReview(ctx, req.Cwd, number, in)
}

func normalizeReviewInput(req protocol.ForgePRReviewRequest) (ReviewInput, error) {
	in := ReviewInput{Event: strings.ToUpper(strings.TrimSpace(req.Event)), Body: strings.TrimSpace(req.Body)}
	if in.Event == "" {
		in.Event = protocol.PRReviewComment
	}
	switch in.Event {
	case protocol.PRReviewComment, protocol.PRReviewApprove, protocol.PRReviewRequestChanges:
	default:
		return ReviewInput{}, fmt.Errorf("unsupported review event %q", req.Event)
	}
	for _, c := range req.Comments {
		c.Path = strings.TrimSpace(c.Path)
		c.Body = strings.TrimSpace(c.Body)
		if c.Path == "" || c.Line <= 0 || c.Body == "" {
			return ReviewInput{}, errors.New("inline review comments need a path, a line and text")
		}
		if c.StartLine >= c.Line {
			c.StartLine = 0
		}
		in.Comments = append(in.Comments, c)
	}
	switch {
	case in.Event == protocol.PRReviewComment && in.Body == "" && len(in.Comments) == 0:
		return ReviewInput{}, errors.New("a comment review needs a summary or inline comments")
	case in.Event == protocol.PRReviewRequestChanges && in.Body == "":
		return ReviewInput{}, errors.New("requesting changes needs a summary")
	}
	return in, nil
}

// changeRequestTarget resolves cwd's forge adapter and the change request number; 0 means the current branch's change request.
func (s *Service) changeRequestTarget(ctx context.Context, cwd string, number int) (Forge, int, error) {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return nil, 0, err
	}
	if number > 0 {
		return f, number, nil
	}
	pr, err := f.CurrentPR(ctx, cwd)
	if err != nil {
		return nil, 0, err
	}
	if pr == nil {
		return nil, 0, fmt.Errorf("no %s for the current branch", protocol.LookupForgeDefinition(f.ID()).ChangeRequestNoun)
	}
	return f, pr.Number, nil
}

// --- GitHub: GraphQL mutations through gh ---

const (
	ghThreadReplyMutation = `mutation($threadId: ID!, $body: String!) {
  addPullRequestReviewThreadReply(input: {pullRequestReviewThreadId: $threadId, body: $body}) { comment { id url } }
}`
	ghResolveThreadMutation = `mutation($threadId: ID!) {
  resolveReviewThread(input: {threadId: $threadId}) { thread { id isResolved } }
}`
	ghUnresolveThreadMutation = `mutation($threadId: ID!) {
  unresolveReviewThread(input: {threadId: $threadId}) { thread { id isResolved } }
}`
	ghPullRequestIDQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { pullRequest(number: $number) { id } }
}`
	ghAddReviewMutation = `mutation($pullRequestId: ID!, $event: PullRequestReviewEvent!, $body: String, $threads: [DraftPullRequestReviewThread], $commitOID: GitObjectID) {
  addPullRequestReview(input: {pullRequestId: $pullRequestId, event: $event, body: $body, threads: $threads, commitOID: $commitOID}) { pullRequestReview { id url } }
}`
)

// githubGraphQL sends one GraphQL request as a JSON body through `gh api graphql --input -`, so variables of any shape (review threads) keep their types, and decodes the data object into out.
func githubGraphQL(ctx context.Context, cwd, host, query string, vars map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	args := []string{"api", "graphql", "--input", "-"}
	if host != "" && host != "github.com" {
		args = append(args, "--hostname", host)
	}
	stdout, err := forgeCLIInput(ctx, cwd, "gh", body, args...)
	if err != nil {
		return err
	}
	var resp struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &resp); err != nil {
		return fmt.Errorf("gh api graphql returned invalid JSON: %w", err)
	}
	if len(resp.Errors) > 0 {
		return errors.New(resp.Errors[0].Message)
	}
	if out == nil || len(resp.Data) == 0 {
		return nil
	}
	return json.Unmarshal(resp.Data, out)
}

// githubTarget returns the GitHub host and owner/name of cwd's origin, falling back to gh's own repository resolution when origin is not on a recognized forge.
func (g githubForge) githubTarget(ctx context.Context, cwd string) (host, owner, name string, err error) {
	if info := g.svc.ForgeInfo(ctx, cwd); info != nil && info.ID == "github" {
		if o, n, ok := strings.Cut(info.RepoPath, "/"); ok && o != "" && n != "" {
			return info.Host, o, n, nil
		}
	}
	owner, name, err = g.svc.GitHubRepo(ctx, cwd)
	return "", owner, name, err
}

func (g githubForge) ReplyToThread(ctx context.Context, cwd string, _ int, threadID, body string) error {
	host, _, _, err := g.githubTarget(ctx, cwd)
	if err != nil {
		return err
	}
	return githubGraphQL(ctx, cwd, host, ghThreadReplyMutation, map[string]any{"threadId": threadID, "body": body}, nil)
}

func (g githubForge) SetThreadResolved(ctx context.Context, cwd string, _ int, threadID string, resolved bool) error {
	host, _, _, err := g.githubTarget(ctx, cwd)
	if err != nil {
		return err
	}
	mutation := ghUnresolveThreadMutation
	if resolved {
		mutation = ghResolveThreadMutation
	}
	return githubGraphQL(ctx, cwd, host, mutation, map[string]any{"threadId": threadID}, nil)
}

// SubmitReview looks up the pull request's node id and submits addPullRequestReview with the inline comments as draft threads on the RIGHT side.
func (g githubForge) SubmitReview(ctx context.Context, cwd string, number int, in ReviewInput) error {
	host, owner, name, err := g.githubTarget(ctx, cwd)
	if err != nil {
		return err
	}
	var pr struct {
		Repository struct {
			PullRequest *struct {
				ID string `json:"id"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := githubGraphQL(ctx, cwd, host, ghPullRequestIDQuery, map[string]any{"owner": owner, "name": name, "number": number}, &pr); err != nil {
		return err
	}
	if pr.Repository.PullRequest == nil || pr.Repository.PullRequest.ID == "" {
		return fmt.Errorf("pull request #%d not found", number)
	}
	return githubGraphQL(ctx, cwd, host, ghAddReviewMutation, githubReviewVariables(pr.Repository.PullRequest.ID, in), nil)
}

// githubReviewVariables builds the addPullRequestReview variables; a multi-line comment sets startLine and startSide, and a pinned head sets commitOID.
func githubReviewVariables(prID string, in ReviewInput) map[string]any {
	threads := make([]map[string]any, 0, len(in.Comments))
	for _, c := range in.Comments {
		t := map[string]any{"path": c.Path, "line": c.Line, "side": "RIGHT", "body": c.Body}
		if c.StartLine > 0 {
			t["startLine"] = c.StartLine
			t["startSide"] = "RIGHT"
		}
		threads = append(threads, t)
	}
	vars := map[string]any{"pullRequestId": prID, "event": in.Event, "threads": threads}
	if in.Body != "" {
		vars["body"] = in.Body
	}
	if in.HeadSHA != "" {
		vars["commitOID"] = in.HeadSHA
	}
	return vars
}

// --- GitLab: REST through glab api ---

// glabJSON sends a JSON body to a GitLab REST endpoint of cwd's project (glab expands :fullpath from the checkout).
func glabJSON(ctx context.Context, cwd, method, endpoint string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = forgeCLIInput(ctx, cwd, "glab", b, "api", "--method", method, "-H", "Content-Type: application/json", "--input", "-", endpoint)
	return err
}

func gitlabMREndpoint(number int) (string, error) {
	ref, err := gitlabNumberArg(number)
	if err != nil {
		return "", err
	}
	return "projects/:fullpath/merge_requests/" + ref, nil
}

func gitlabDiscussionID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, "/?#&") || strings.HasPrefix(id, "-") {
		return "", fmt.Errorf("invalid GitLab discussion id %q", id)
	}
	return id, nil
}

func (gitlabForge) ReplyToThread(ctx context.Context, cwd string, number int, threadID, body string) error {
	mr, err := gitlabMREndpoint(number)
	if err != nil {
		return err
	}
	id, err := gitlabDiscussionID(threadID)
	if err != nil {
		return err
	}
	return glabJSON(ctx, cwd, "POST", mr+"/discussions/"+id+"/notes", map[string]any{"body": body})
}

func (gitlabForge) SetThreadResolved(ctx context.Context, cwd string, number int, threadID string, resolved bool) error {
	mr, err := gitlabMREndpoint(number)
	if err != nil {
		return err
	}
	id, err := gitlabDiscussionID(threadID)
	if err != nil {
		return err
	}
	return glabJSON(ctx, cwd, "PUT", mr+"/discussions/"+id, map[string]any{"resolved": resolved})
}

// SubmitReview maps a review onto GitLab: inline comments become diff discussions positioned on the MR's diff_refs, the summary a note, and APPROVE an approval, which GitLab refuses with 409 when a pinned head is no longer the merge request's head. GitLab has no REST "request changes".
func (g gitlabForge) SubmitReview(ctx context.Context, cwd string, number int, in ReviewInput) error {
	if in.Event == protocol.PRReviewRequestChanges {
		return unsupportedForgeWrite("gitlab", "requesting changes")
	}
	mr, err := gitlabMREndpoint(number)
	if err != nil {
		return err
	}
	if len(in.Comments) > 0 {
		var detail struct {
			DiffRefs *struct {
				BaseSHA  string `json:"base_sha"`
				HeadSHA  string `json:"head_sha"`
				StartSHA string `json:"start_sha"`
			} `json:"diff_refs"`
		}
		if err := forgeCLIJSON(ctx, cwd, "glab", &detail, "api", mr); err != nil {
			return err
		}
		if detail.DiffRefs == nil {
			return errors.New("GitLab did not report the merge request's diff refs")
		}
		for _, c := range in.Comments {
			pos := map[string]any{
				"position_type": "text",
				"base_sha":      detail.DiffRefs.BaseSHA,
				"head_sha":      detail.DiffRefs.HeadSHA,
				"start_sha":     detail.DiffRefs.StartSHA,
				"old_path":      c.Path,
				"new_path":      c.Path,
				"new_line":      c.Line,
			}
			if err := glabJSON(ctx, cwd, "POST", mr+"/discussions", map[string]any{"body": c.Body, "position": pos}); err != nil {
				return err
			}
		}
	}
	if in.Body != "" {
		if err := glabJSON(ctx, cwd, "POST", mr+"/notes", map[string]any{"body": in.Body}); err != nil {
			return err
		}
	}
	if in.Event == protocol.PRReviewApprove {
		if in.HeadSHA != "" {
			return glabJSON(ctx, cwd, "POST", mr+"/approve", map[string]any{"sha": in.HeadSHA})
		}
		_, err := forgeCLI(ctx, cwd, "glab", "api", "--method", "POST", mr+"/approve")
		return err
	}
	return nil
}

// --- Gitea family: REST through tea api ---

// ReplyToThread is not offered by the Gitea API, which has no reply-to-review-comment endpoint.
func (g giteaForge) ReplyToThread(context.Context, string, int, string, string) error {
	return unsupportedForgeWrite(g.id, "replying to review threads")
}

// SetThreadResolved is not offered by the Gitea API: conversations are resolved from the web UI only.
func (g giteaForge) SetThreadResolved(context.Context, string, int, string, bool) error {
	return unsupportedForgeWrite(g.id, "resolving review threads")
}

// giteaReviewEvents maps the review events onto Gitea's ReviewStateType.
var giteaReviewEvents = map[string]string{
	protocol.PRReviewComment:        "COMMENT",
	protocol.PRReviewApprove:        "APPROVED",
	protocol.PRReviewRequestChanges: "REQUEST_CHANGES",
}

// SubmitReview posts repos/{owner}/{repo}/pulls/{index}/reviews with the inline comments at their new-side line, pinned to commit_id when the head is pinned.
func (g giteaForge) SubmitReview(ctx context.Context, cwd string, number int, in ReviewInput) error {
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	comments := make([]map[string]any, 0, len(in.Comments))
	for _, c := range in.Comments {
		comments = append(comments, map[string]any{"path": c.Path, "body": c.Body, "new_position": c.Line})
	}
	review := map[string]any{"event": giteaReviewEvents[in.Event], "body": in.Body, "comments": comments}
	if in.HeadSHA != "" {
		review["commit_id"] = in.HeadSHA
	}
	b, err := json.Marshal(review)
	if err != nil {
		return err
	}
	_, err = forgeCLIInput(ctx, cwd, "tea", b, "api", "--method", "POST", "-d", "@-", repoPath+"/pulls/"+strconv.Itoa(number)+"/reviews")
	return err
}
