//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Forge operations behind Kaji's session MCP pull request and issue tools, ported from T3 Code's pull request and issue toolkits (apps/server/src/mcp/toolkits/pullRequests/tools.ts, issues/tools.ts): reading a change request with its head commit, checks and review threads, editing it, commenting, closing or reopening issues, and reading failing CI logs.

// ErrHeadMoved reports that a change request's head is no longer the commit the caller read, so an approval or merge would cover commits nobody reviewed.
var ErrHeadMoved = errors.New("the head moved")

// minHeadSHALength is the shortest abbreviated commit accepted as an expected head.
const minHeadSHALength = 7

// requireHead reads change request number and returns its full head commit, refusing when it no longer starts with expected (a full SHA or an abbreviation of at least minHeadSHALength characters).
func (s *Service) requireHead(ctx context.Context, f Forge, cwd string, number int, expected string) (string, error) {
	expected = strings.ToLower(strings.TrimSpace(expected))
	if len(expected) < minHeadSHALength {
		return "", fmt.Errorf("expected head commit %q is too short: pass the full headSha read from the change request", expected)
	}
	pr, err := f.GetPR(ctx, cwd, number)
	if err != nil {
		return "", err
	}
	def := protocol.LookupForgeDefinition(f.ID())
	head := strings.TrimSpace(pr.HeadSHA)
	if head == "" {
		return "", fmt.Errorf("%s did not report the head commit of %s%d", def.DisplayName, def.ChangeRequestPrefix, number)
	}
	if !strings.HasPrefix(strings.ToLower(head), expected) {
		return "", fmt.Errorf("%w: %s%d is now at %s, not %s; read it again and review the new commits", ErrHeadMoved, def.ChangeRequestPrefix, number, head, expected)
	}
	return head, nil
}

// ReadChangeRequestDetail reads a change request (0 means the current branch's) with its head commit, checks and review threads; resolved threads are left out unless includeResolved. A forge that cannot list threads, or a failed thread read, leaves Threads empty with a note instead of failing the read.
func (s *Service) ReadChangeRequestDetail(ctx context.Context, cwd string, number int, includeResolved bool) (protocol.ChangeRequestDetail, error) {
	f, number, err := s.changeRequestTarget(ctx, cwd, number)
	if err != nil {
		return protocol.ChangeRequestDetail{}, err
	}
	pr, err := f.GetPR(ctx, cwd, number)
	if err != nil {
		return protocol.ChangeRequestDetail{}, err
	}
	detail := protocol.ChangeRequestDetail{PullRequestInfo: *stampPR(pr, f.ID()), Threads: []protocol.PRThread{}}
	threads, err := f.ReviewThreads(ctx, cwd, number)
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		detail.ThreadsNote = err.Error()
	case err != nil:
		detail.ThreadsNote = "review threads could not be read: " + err.Error()
	}
	for _, th := range threads {
		if includeResolved || !th.IsResolved {
			detail.Threads = append(detail.Threads, th)
		}
	}
	return detail, nil
}

// UpdateChangeRequest edits a change request's title, body, base branch or open/closed state and returns it as read back.
func (s *Service) UpdateChangeRequest(ctx context.Context, req protocol.ChangeRequestUpdateRequest) (*protocol.PullRequestInfo, error) {
	req.Title = strings.TrimSpace(req.Title)
	req.Base = strings.TrimSpace(req.Base)
	req.State = strings.ToLower(strings.TrimSpace(req.State))
	switch req.State {
	case "", "open", "closed":
	default:
		return nil, fmt.Errorf("unsupported change request state %q: use open or closed", req.State)
	}
	if req.Title == "" && req.Body == nil && req.Base == "" && req.State == "" {
		return nil, errors.New("nothing to update: pass a title, body, base or state")
	}
	f, number, err := s.changeRequestTarget(ctx, req.Cwd, req.Number)
	if err != nil {
		return nil, err
	}
	if err := f.UpdatePR(ctx, req.Cwd, number, req); err != nil {
		return nil, err
	}
	pr, err := f.GetPR(ctx, req.Cwd, number)
	return stampPR(pr, f.ID()), err
}

// CommentOnForgeItem posts a conversation comment on an issue or a change request (0 means the current branch's change request).
func (s *Service) CommentOnForgeItem(ctx context.Context, req protocol.ForgeCommentRequest) error {
	body := strings.TrimSpace(req.Body)
	if body == "" {
		return errors.New("comment text is required")
	}
	switch req.Kind {
	case protocol.ForgeItemChangeRequest:
		f, number, err := s.changeRequestTarget(ctx, req.Cwd, req.Number)
		if err != nil {
			return err
		}
		return f.Comment(ctx, req.Cwd, req.Kind, number, body)
	case protocol.ForgeItemIssue:
		if req.Number <= 0 {
			return errors.New("issue number is required")
		}
		f, err := s.changeRequestForgeFor(ctx, req.Cwd)
		if err != nil {
			return err
		}
		return f.Comment(ctx, req.Cwd, req.Kind, req.Number, body)
	}
	return fmt.Errorf("unsupported forge item kind %q", req.Kind)
}

// SetForgeIssueState closes or reopens an issue and returns it as read back.
func (s *Service) SetForgeIssueState(ctx context.Context, req protocol.ForgeIssueStateRequest) (*protocol.ForgeIssue, error) {
	state := strings.ToLower(strings.TrimSpace(req.State))
	if state != "open" && state != "closed" {
		return nil, fmt.Errorf("unsupported issue state %q: use open or closed", req.State)
	}
	if req.Number <= 0 {
		return nil, errors.New("issue number is required")
	}
	f, err := s.changeRequestForgeFor(ctx, req.Cwd)
	if err != nil {
		return nil, err
	}
	if err := f.SetIssueState(ctx, req.Cwd, req.Number, state); err != nil {
		return nil, err
	}
	is, err := f.GetIssue(ctx, req.Cwd, req.Number)
	if is != nil {
		is.Provider = f.ID()
	}
	return is, err
}

// ChangeRequestCILogs reads the log tails of a change request's failing checks, or of the one check named req.Check, at most failedCheckJobLimit checks. A check whose log cannot be read carries the reason in Detail.
func (s *Service) ChangeRequestCILogs(ctx context.Context, req protocol.CILogsRequest) (protocol.CILogs, error) {
	tail := req.TailLines
	if tail <= 0 {
		tail = protocol.DefaultCILogTailLines
	}
	tail = min(tail, protocol.MaxCILogTailLines)
	f, number, err := s.changeRequestTarget(ctx, req.Cwd, req.Number)
	if err != nil {
		return protocol.CILogs{}, err
	}
	pr, err := f.GetPR(ctx, req.Cwd, number)
	if err != nil {
		return protocol.CILogs{}, err
	}
	out := protocol.CILogs{Number: pr.Number, URL: pr.URL, HeadSHA: pr.HeadSHA, Checks: []protocol.CICheckLog{}}
	selected, err := selectLogChecks(pr.Checks, req.Check)
	if err != nil {
		return out, err
	}
	for _, c := range selected {
		entry := protocol.CICheckLog{Name: c.Name, Conclusion: c.Conclusion, URL: c.URL}
		log, truncated, err := f.CheckLog(ctx, req.Cwd, c, tail)
		if err != nil {
			entry.Detail = err.Error()
		} else {
			entry.Log, entry.Truncated = log, truncated
		}
		out.Checks = append(out.Checks, entry)
	}
	return out, nil
}

// selectLogChecks picks the check named name (case-insensitively), or every failed check when name is empty, capped at failedCheckJobLimit.
func selectLogChecks(checks []protocol.CICheck, name string) ([]protocol.CICheck, error) {
	name = strings.TrimSpace(name)
	if name != "" {
		for _, c := range checks {
			if strings.EqualFold(c.Name, name) {
				return []protocol.CICheck{c}, nil
			}
		}
		names := make([]string, 0, len(checks))
		for _, c := range checks {
			names = append(names, c.Name)
		}
		return nil, fmt.Errorf("no check named %q; checks: %s", name, strings.Join(names, ", "))
	}
	var failed []protocol.CICheck
	for _, c := range checks {
		if isFailedConclusion(c.Conclusion) && len(failed) < failedCheckJobLimit {
			failed = append(failed, c)
		}
	}
	return failed, nil
}

// threadsFromTimeline groups review comments into their threads in first-comment order.
func threadsFromTimeline(items []protocol.PRTimelineItem) []protocol.PRThread {
	var threads []protocol.PRThread
	index := map[string]int{}
	for _, it := range items {
		if it.ThreadID == "" {
			continue
		}
		if i, ok := index[it.ThreadID]; ok {
			threads[i].Comments = append(threads[i].Comments, it)
			continue
		}
		index[it.ThreadID] = len(threads)
		threads = append(threads, protocol.PRThread{ID: it.ThreadID, Path: it.Path, Line: it.Line, StartLine: it.StartLine, IsResolved: it.IsResolved, IsOutdated: it.IsOutdated, Comments: []protocol.PRTimelineItem{it}})
	}
	return threads
}

// --- GitHub: REST and GraphQL through gh ---

// githubREST sends a JSON body to a GitHub REST endpoint through `gh api --input -`; gh exits non-zero on HTTP errors.
func githubREST(ctx context.Context, cwd, host, method, endpoint string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	args := []string{"api", "--method", method, endpoint, "--input", "-"}
	if host != "" && host != "github.com" {
		args = append(args, "--hostname", host)
	}
	_, err = forgeCLIInput(ctx, cwd, "gh", b, args...)
	return err
}

func (g githubForge) repoEndpoint(ctx context.Context, cwd string) (host, endpoint string, err error) {
	host, owner, name, err := g.githubTarget(ctx, cwd)
	if err != nil {
		return "", "", err
	}
	return host, "repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name), nil
}

// UpdatePR patches repos/{owner}/{repo}/pulls/{number}.
func (g githubForge) UpdatePR(ctx context.Context, cwd string, number int, in protocol.ChangeRequestUpdateRequest) error {
	host, repo, err := g.repoEndpoint(ctx, cwd)
	if err != nil {
		return err
	}
	patch := map[string]any{}
	if in.Title != "" {
		patch["title"] = in.Title
	}
	if in.Body != nil {
		patch["body"] = *in.Body
	}
	if in.Base != "" {
		patch["base"] = in.Base
	}
	if in.State != "" {
		patch["state"] = in.State
	}
	return githubREST(ctx, cwd, host, "PATCH", repo+"/pulls/"+strconv.Itoa(number), patch)
}

// Comment posts to repos/{owner}/{repo}/issues/{number}/comments, which takes conversation comments for issues and pull requests alike.
func (g githubForge) Comment(ctx context.Context, cwd, _ string, number int, body string) error {
	host, repo, err := g.repoEndpoint(ctx, cwd)
	if err != nil {
		return err
	}
	return githubREST(ctx, cwd, host, "POST", repo+"/issues/"+strconv.Itoa(number)+"/comments", map[string]any{"body": body})
}

func (g githubForge) SetIssueState(ctx context.Context, cwd string, number int, state string) error {
	host, repo, err := g.repoEndpoint(ctx, cwd)
	if err != nil {
		return err
	}
	return githubREST(ctx, cwd, host, "PATCH", repo+"/issues/"+strconv.Itoa(number), map[string]any{"state": state})
}

// ReviewThreads reads the pull request's review threads through the GraphQL activity query the PR panel uses.
func (g githubForge) ReviewThreads(ctx context.Context, cwd string, number int) ([]protocol.PRThread, error) {
	tl, err := g.svc.PRActivity(ctx, cwd, number)
	if err != nil {
		return nil, err
	}
	return threadsFromTimeline(tl.Items), nil
}

// CheckLog reads the failed jobs of a GitHub Actions check through CheckDetails (`gh run view --log-failed`); other check providers have no log gh can read.
func (g githubForge) CheckLog(ctx context.Context, cwd string, check protocol.CICheck, tailLines int) (string, bool, error) {
	if runID, _ := ParseActionsCheckURL(check.URL); runID == 0 {
		return "", false, unsupportedForgeWrite("github", "reading logs of checks outside GitHub Actions")
	}
	d, err := g.svc.CheckDetails(ctx, protocol.CheckDetailsRequest{Cwd: cwd, Name: check.Name, URL: check.URL, TailLines: tailLines})
	if err != nil {
		return "", false, err
	}
	var parts []string
	for _, j := range d.FailedJobs {
		if j.LogTail == "" {
			continue
		}
		if len(d.FailedJobs) == 1 {
			parts = append(parts, j.LogTail)
		} else {
			parts = append(parts, "== "+j.Name+" ==\n"+j.LogTail)
		}
	}
	if len(parts) == 0 {
		return "", false, errors.New("no failed job log is available for this check")
	}
	return strings.Join(parts, "\n\n"), d.Truncated, nil
}

// --- GitLab: REST through glab api ---

func (gitlabForge) UpdatePR(ctx context.Context, cwd string, number int, in protocol.ChangeRequestUpdateRequest) error {
	mr, err := gitlabMREndpoint(number)
	if err != nil {
		return err
	}
	put := map[string]any{}
	if in.Title != "" {
		put["title"] = in.Title
	}
	if in.Body != nil {
		put["description"] = *in.Body
	}
	if in.Base != "" {
		put["target_branch"] = in.Base
	}
	if ev := gitlabStateEvent(in.State); ev != "" {
		put["state_event"] = ev
	}
	return glabJSON(ctx, cwd, "PUT", mr, put)
}

// gitlabStateEvent maps open/closed onto GitLab's state_event.
func gitlabStateEvent(state string) string {
	switch state {
	case "open":
		return "reopen"
	case "closed":
		return "close"
	}
	return ""
}

func (gitlabForge) Comment(ctx context.Context, cwd, kind string, number int, body string) error {
	if number <= 0 {
		return errors.New("number is required")
	}
	endpoint := "projects/:fullpath/issues/" + strconv.Itoa(number) + "/notes"
	if kind == protocol.ForgeItemChangeRequest {
		endpoint = "projects/:fullpath/merge_requests/" + strconv.Itoa(number) + "/notes"
	}
	return glabJSON(ctx, cwd, "POST", endpoint, map[string]any{"body": body})
}

func (gitlabForge) SetIssueState(ctx context.Context, cwd string, number int, state string) error {
	return glabJSON(ctx, cwd, "PUT", "projects/:fullpath/issues/"+strconv.Itoa(number), map[string]any{"state_event": gitlabStateEvent(state)})
}

// gitlabThreadNote is a note of a merge request discussion as the discussions endpoint returns it.
type gitlabThreadNote struct {
	ID         int    `json:"id"`
	Body       string `json:"body"`
	System     bool   `json:"system"`
	Resolvable bool   `json:"resolvable"`
	Resolved   bool   `json:"resolved"`
	CreatedAt  string `json:"created_at"`
	Author     struct {
		Username string `json:"username"`
	} `json:"author"`
	Position *struct {
		NewPath string `json:"new_path"`
		OldPath string `json:"old_path"`
		NewLine *int   `json:"new_line"`
		OldLine *int   `json:"old_line"`
	} `json:"position"`
}

// gitlabDiscussions reads every page of a merge request's discussions, up to 1000 of them; args are glab's, the endpoint last. GitLab lists the oldest first, so the newest are on the last page.
func gitlabDiscussions[T any](ctx context.Context, cwd string, args ...string) ([]T, error) {
	const perPage = 100
	endpoint := args[len(args)-1]
	var all []T
	for page := 1; page <= 10; page++ {
		var batch []T
		args[len(args)-1] = fmt.Sprintf("%s?per_page=%d&page=%d", endpoint, perPage, page)
		if err := forgeCLIJSON(ctx, cwd, "glab", &batch, args...); err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < perPage {
			break
		}
	}
	return all, nil
}

// ReviewThreads lists the merge request's resolvable discussions; their ids are what ReplyToThread and SetThreadResolved take.
func (gitlabForge) ReviewThreads(ctx context.Context, cwd string, number int) ([]protocol.PRThread, error) {
	mr, err := gitlabMREndpoint(number)
	if err != nil {
		return nil, err
	}
	type discussion struct {
		ID    string             `json:"id"`
		Notes []gitlabThreadNote `json:"notes"`
	}
	discussions, err := gitlabDiscussions[discussion](ctx, cwd, "api", mr+"/discussions")
	if err != nil {
		return nil, err
	}
	var threads []protocol.PRThread
	for _, d := range discussions {
		th := protocol.PRThread{ID: d.ID, IsResolved: true}
		for _, n := range d.Notes {
			if n.System || !n.Resolvable {
				continue
			}
			if len(th.Comments) == 0 && n.Position != nil {
				th.Path = n.Position.NewPath
				if th.Path == "" {
					th.Path = n.Position.OldPath
				}
				if n.Position.NewLine != nil {
					th.Line = *n.Position.NewLine
				} else if n.Position.OldLine != nil {
					th.Line = *n.Position.OldLine
				}
			}
			th.IsResolved = th.IsResolved && n.Resolved
			th.Comments = append(th.Comments, protocol.PRTimelineItem{ID: strconv.Itoa(n.ID), Kind: "review_comment", Author: n.Author.Username, Body: n.Body, CreatedAt: parseForgeTime(n.CreatedAt), ThreadID: d.ID, Path: th.Path, Line: th.Line})
		}
		if len(th.Comments) > 0 {
			for i := range th.Comments {
				th.Comments[i].IsResolved = th.IsResolved
			}
			threads = append(threads, th)
		}
	}
	return threads, nil
}

// gitlabJobURL matches a job's web URL (…/group/project/-/jobs/123).
var gitlabJobURL = regexp.MustCompile(`^/(.+)/-/jobs/(\d+)/?$`)

// CheckLog reads a pipeline job's trace through projects/{project}/jobs/{id}/trace, the project taken from the job URL so jobs of fork pipelines resolve too.
func (gitlabForge) CheckLog(ctx context.Context, cwd string, check protocol.CICheck, tailLines int) (string, bool, error) {
	u, err := url.Parse(check.URL)
	if err != nil {
		return "", false, unsupportedForgeWrite("gitlab", "reading logs of checks without a job URL")
	}
	m := gitlabJobURL.FindStringSubmatch(u.Path)
	if m == nil {
		return "", false, unsupportedForgeWrite("gitlab", "reading logs of checks without a job URL")
	}
	trace, err := forgeCLI(ctx, cwd, "glab", "api", "projects/"+url.PathEscape(m[1])+"/jobs/"+m[2]+"/trace")
	if err != nil {
		return "", false, err
	}
	log, truncated := tailLogLines(trace, tailLines)
	return log, truncated, nil
}

// --- Gitea family: REST through tea api ---

// giteaAPIWrite sends a JSON body to a Gitea REST endpoint. tea api exits 0 on HTTP errors, so an error object in the response ({"message": ...} without an id) becomes the error.
func giteaAPIWrite(ctx context.Context, cwd, method, endpoint string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	stdout, err := forgeCLIInput(ctx, cwd, "tea", b, "api", "--method", method, "-d", "@-", endpoint)
	if err != nil {
		return err
	}
	if stdout = strings.TrimSpace(stdout); stdout == "" {
		return nil
	}
	var resp map[string]any
	if json.Unmarshal([]byte(stdout), &resp) != nil {
		line, _, _ := strings.Cut(stdout, "\n")
		return fmt.Errorf("the server did not answer as Gitea does: %.200s", line)
	}
	if msg, _ := resp["message"].(string); msg != "" && resp["id"] == nil && resp["number"] == nil {
		return errors.New(msg)
	}
	return nil
}

func (g giteaForge) UpdatePR(ctx context.Context, cwd string, number int, in protocol.ChangeRequestUpdateRequest) error {
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	patch := map[string]any{}
	if in.Title != "" {
		patch["title"] = in.Title
	}
	if in.Body != nil {
		patch["body"] = *in.Body
	}
	if in.Base != "" {
		patch["base"] = in.Base
	}
	if in.State != "" {
		patch["state"] = in.State
	}
	return giteaAPIWrite(ctx, cwd, "PATCH", repoPath+"/pulls/"+strconv.Itoa(number), patch)
}

// Comment posts to repos/{owner}/{repo}/issues/{index}/comments, shared by issues and pull requests.
func (g giteaForge) Comment(ctx context.Context, cwd, _ string, number int, body string) error {
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	return giteaAPIWrite(ctx, cwd, "POST", repoPath+"/issues/"+strconv.Itoa(number)+"/comments", map[string]any{"body": body})
}

func (g giteaForge) SetIssueState(ctx context.Context, cwd string, number int, state string) error {
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	return giteaAPIWrite(ctx, cwd, "PATCH", repoPath+"/issues/"+strconv.Itoa(number), map[string]any{"state": state})
}

// ReviewThreads is not offered: Gitea review comments can be neither replied to nor resolved through the API, so they are not threads a session can act on.
func (g giteaForge) ReviewThreads(context.Context, string, int) ([]protocol.PRThread, error) {
	return nil, unsupportedForgeWrite(g.id, "listing review threads")
}

// CheckLog is not offered: the job index in an Actions URL is not the job id the logs endpoint takes, and commit statuses carry no log.
func (g giteaForge) CheckLog(context.Context, string, protocol.CICheck, int) (string, bool, error) {
	return "", false, unsupportedForgeWrite(g.id, "reading CI logs")
}
