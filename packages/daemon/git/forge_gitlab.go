//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// gitlabForge talks to GitLab (gitlab.com and self-managed) through glab, ported from Paseo's gitlab-service.ts.
type gitlabForge struct{}

func (gitlabForge) ID() string { return "gitlab" }

type gitlabPipeline struct {
	ID        int    `json:"id"`
	ProjectID *int   `json:"project_id"`
	Status    string `json:"status"`
	Ref       string `json:"ref"`
	SHA       string `json:"sha"`
	WebURL    string `json:"web_url"`
}

type gitlabMR struct {
	IID                       int                       `json:"iid"`
	Title                     string                    `json:"title"`
	WebURL                    string                    `json:"web_url"`
	State                     string                    `json:"state"`
	SourceBranch              string                    `json:"source_branch"`
	TargetBranch              string                    `json:"target_branch"`
	SHA                       string                    `json:"sha"`
	MergeCommitSHA            string                    `json:"merge_commit_sha"`
	SquashCommitSHA           string                    `json:"squash_commit_sha"`
	SourceProjectID           *int                      `json:"source_project_id"`
	TargetProjectID           *int                      `json:"target_project_id"`
	Draft                     bool                      `json:"draft"`
	WorkInProgress            bool                      `json:"work_in_progress"`
	HasConflicts              bool                      `json:"has_conflicts"`
	MergeWhenPipelineSucceeds bool                      `json:"merge_when_pipeline_succeeds"`
	MergedAt                  *string                   `json:"merged_at"`
	DetailedMergeStatus       *string                   `json:"detailed_merge_status"`
	MergeStatus               string                    `json:"merge_status"`
	Description               string                    `json:"description"`
	Labels                    []string                  `json:"labels"`
	UpdatedAt                 string                    `json:"updated_at"`
	Author                    struct{ Username string } `json:"author"`
	References                struct{ Full string }     `json:"references"`
	HeadPipeline              *gitlabPipeline           `json:"head_pipeline"`
}

type gitlabIssue struct {
	IID         int      `json:"iid"`
	Title       string   `json:"title"`
	WebURL      string   `json:"web_url"`
	State       string   `json:"state"`
	Description string   `json:"description"`
	Labels      []string `json:"labels"`
	UpdatedAt   string   `json:"updated_at"`
	Author      struct {
		Username string `json:"username"`
	} `json:"author"`
	References struct {
		Full string `json:"full"`
	} `json:"references"`
}

type gitlabJob struct {
	ID           int      `json:"id"`
	Name         string   `json:"name"`
	Stage        string   `json:"stage"`
	Status       string   `json:"status"`
	AllowFailure bool     `json:"allow_failure"`
	WebURL       string   `json:"web_url"`
	Duration     *float64 `json:"duration"`
}

// gitlabActivePipelineStatuses mirrors GITLAB_ACTIVE_PIPELINE_STATUSES in Paseo's protocol/src/gitlab-pipeline.ts.
var gitlabActivePipelineStatuses = map[string]bool{"created": true, "waiting_for_resource": true, "preparing": true, "pending": true, "running": true, "canceling": true, "scheduled": true}

func mapGitLabMRState(state string) string {
	switch state {
	case "opened":
		return "open"
	case "merged":
		return "merged"
	}
	return "closed"
}

// gitlabMergeReady uses detailed_merge_status (GitLab 15.6+) and falls back to legacy merge_status on older self-managed instances.
func gitlabMergeReady(mr gitlabMR) bool {
	if mr.DetailedMergeStatus != nil {
		return *mr.DetailedMergeStatus == "mergeable"
	}
	return mr.MergeStatus == "can_be_merged" && !mr.HasConflicts
}

// gitlabProjectPath extracts "group/project" from a full reference such as "group/project!12".
func gitlabProjectPath(full string) string {
	p := full
	if i := strings.IndexAny(p, "!#"); i >= 0 {
		p = p[:i]
	}
	return p
}

func (mr gitlabMR) toPR() *protocol.PullRequestInfo {
	state := mapGitLabMRState(mr.State)
	if mr.MergedAt != nil && *mr.MergedAt != "" {
		state = "merged"
	}
	return &protocol.PullRequestInfo{
		Number:           mr.IID,
		Title:            mr.Title,
		Body:             mr.Description,
		State:            state,
		URL:              mr.WebURL,
		Author:           mr.Author.Username,
		HeadBranch:       mr.SourceBranch,
		HeadSHA:          mr.SHA,
		BaseBranch:       mr.TargetBranch,
		Draft:            mr.Draft || mr.WorkInProgress,
		Mergeable:        gitlabMergeable(mr),
		MergeStateStatus: gitlabMergeState(mr),
		AutoMerge:        mr.MergeWhenPipelineSucceeds,
		UpdatedAt:        parseForgeTime(mr.UpdatedAt),
		Forge:            "gitlab",
		ProjectPath:      gitlabProjectPath(mr.References.Full),
	}
}

func (is gitlabIssue) toIssue() protocol.ForgeIssue {
	state := is.State
	if state == "opened" {
		state = "open"
	}
	return protocol.ForgeIssue{
		Provider:   "gitlab",
		Number:     is.IID,
		Identifier: "#" + strconv.Itoa(is.IID),
		Title:      is.Title,
		Body:       is.Description,
		State:      state,
		URL:        is.WebURL,
		Author:     is.Author.Username,
		Labels:     is.Labels,
		UpdatedAt:  parseForgeTime(is.UpdatedAt),
	}
}

// gitlabJobCheck maps a pipeline job onto the neutral check vocabulary with Paseo's traits: an allowed-failure failure passes with a warning, an optional manual job is skipped, a blocking manual job is pending and needs action.
func gitlabJobCheck(job gitlabJob) protocol.CICheck {
	raw := strings.ToLower(job.Status)
	c := protocol.CICheck{Name: job.Name, URL: job.WebURL}
	switch {
	case raw == "failed" && job.AllowFailure:
		c.Status, c.Conclusion = "completed", "success"
		c.Traits = []string{protocol.ForgeCheckTraitWarning}
	case raw == "manual" && job.AllowFailure:
		c.Status, c.Conclusion = "completed", "skipped"
		c.Traits = []string{protocol.ForgeCheckTraitManual}
	case raw == "manual":
		c.Status = "queued"
		c.Traits = []string{protocol.ForgeCheckTraitManual, protocol.ForgeCheckTraitActionRequired}
	case raw == "success" || raw == "passed":
		c.Status, c.Conclusion = "completed", "success"
	case raw == "failed":
		c.Status, c.Conclusion = "completed", "failure"
	case raw == "canceled" || raw == "cancelled":
		c.Status, c.Conclusion = "completed", "cancelled"
	case raw == "skipped":
		c.Status, c.Conclusion = "completed", "skipped"
	case raw == "running" || raw == "canceling":
		c.Status = "in_progress"
	default:
		c.Status = "queued"
	}
	if job.Stage != "" {
		c.Name = job.Stage + " / " + job.Name
	}
	return c
}

func gitlabNumberArg(n int) (string, error) {
	if n <= 0 {
		return "", errors.New("merge request number is required")
	}
	return strconv.Itoa(n), nil
}

func (gitlabForge) viewMR(ctx context.Context, cwd, ref string) (*gitlabMR, error) {
	if err := assertSafePositional(ref); err != nil {
		return nil, err
	}
	var mr gitlabMR
	if err := forgeCLIJSON(ctx, cwd, "glab", &mr, "mr", "view", ref, "-F", "json"); err != nil {
		return nil, err
	}
	return &mr, nil
}

// pipelineChecks loads the head pipeline's jobs (paged, bounded) through `glab api`.
func (gitlabForge) pipelineChecks(ctx context.Context, cwd string, mr *gitlabMR) []protocol.CICheck {
	if mr.HeadPipeline == nil || mr.HeadPipeline.ID == 0 {
		return nil
	}
	project := ":fullpath"
	switch {
	case mr.HeadPipeline.ProjectID != nil:
		project = strconv.Itoa(*mr.HeadPipeline.ProjectID)
	case mr.TargetProjectID != nil:
		project = strconv.Itoa(*mr.TargetProjectID)
	case gitlabProjectPath(mr.References.Full) != "":
		project = url.PathEscape(gitlabProjectPath(mr.References.Full))
	}
	var jobs []gitlabJob
	for page := 1; page <= 10; page++ {
		var batch []gitlabJob
		endpoint := fmt.Sprintf("projects/%s/pipelines/%d/jobs?per_page=100&page=%d", project, mr.HeadPipeline.ID, page)
		if err := forgeCLIJSON(ctx, cwd, "glab", &batch, "api", endpoint); err != nil {
			break
		}
		jobs = append(jobs, batch...)
		if len(batch) < 100 {
			break
		}
	}
	// glab returns jobs newest-first; ascending id restores creation order.
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].ID < jobs[j].ID })
	checks := make([]protocol.CICheck, 0, len(jobs))
	for _, j := range jobs {
		checks = append(checks, gitlabJobCheck(j))
	}
	return checks
}

// CurrentPR matches the checkout's branch, preferring an open MR, then a terminal MR at the local HEAD, then the most recently updated one.
func (g gitlabForge) CurrentPR(ctx context.Context, cwd string) (*protocol.PullRequestInfo, error) {
	branch, head, err := currentBranchAndHead(ctx, cwd)
	if err != nil {
		return nil, err
	}
	if branch == "" || branch == "HEAD" {
		return nil, nil
	}
	if err := assertSafePositional(branch); err != nil {
		return nil, err
	}
	var list []gitlabMR
	if err := forgeCLIJSON(ctx, cwd, "glab", &list, "mr", "list", "--all", "--source-branch", branch, "--order", "updated_at", "--sort", "desc", "--per-page", "100", "-F", "json"); err != nil {
		if isGitLabNoMRText(err.Error()) {
			return nil, nil
		}
		return nil, err
	}
	var candidates []gitlabMR
	for _, mr := range list {
		if mr.SourceBranch == branch {
			candidates = append(candidates, mr)
		}
	}
	match := pickChangeRequest(len(candidates), func(i int) bool { return mapGitLabMRState(candidates[i].State) == "open" }, func(i int) bool { return head != "" && candidates[i].SHA == head })
	if match < 0 {
		return nil, nil
	}
	mr, err := g.viewMR(ctx, cwd, strconv.Itoa(candidates[match].IID))
	if err != nil {
		return nil, err
	}
	pr := mr.toPR()
	pr.Checks = g.pipelineChecks(ctx, cwd, mr)
	return pr, nil
}

// pickChangeRequest implements Paseo's current change-request rule: an open request, else a terminal request at HEAD, else the first (most recently updated) one; -1 when there are none.
func pickChangeRequest(n int, open func(int) bool, atHead func(int) bool) int {
	for i := 0; i < n; i++ {
		if open(i) {
			return i
		}
	}
	for i := 0; i < n; i++ {
		if atHead(i) {
			return i
		}
	}
	if n > 0 {
		return 0
	}
	return -1
}

var gitlabNoMR = regexp.MustCompile(`(?i)no (open )?merge requests?`)

func isGitLabNoMRText(s string) bool { return gitlabNoMR.MatchString(s) }

func (gitlabForge) ListPRs(ctx context.Context, cwd, state string, limit int) ([]protocol.PullRequestInfo, error) {
	args := []string{"mr", "list", "-F", "json", "-P", strconv.Itoa(limit)}
	switch state {
	case "closed":
		args = append(args, "--closed")
	case "merged":
		args = append(args, "--merged")
	case "all":
		args = append(args, "--all")
	}
	var list []gitlabMR
	if err := forgeCLIJSON(ctx, cwd, "glab", &list, args...); err != nil {
		return nil, err
	}
	out := make([]protocol.PullRequestInfo, 0, len(list))
	for _, mr := range list {
		out = append(out, *mr.toPR())
	}
	return out, nil
}

func (g gitlabForge) GetPR(ctx context.Context, cwd string, number int) (*protocol.PullRequestInfo, error) {
	ref, err := gitlabNumberArg(number)
	if err != nil {
		return nil, err
	}
	mr, err := g.viewMR(ctx, cwd, ref)
	if err != nil {
		return nil, err
	}
	pr := mr.toPR()
	pr.Checks = g.pipelineChecks(ctx, cwd, mr)
	return pr, nil
}

var gitlabMRURL = regexp.MustCompile(`https?://\S+/-/merge_requests/(\d+)`)

func (g gitlabForge) CreatePR(ctx context.Context, cwd string, in CreatePRInput) (*protocol.PullRequestInfo, error) {
	args := []string{"mr", "create", "--title", in.Title, "--description", in.Body, "--source-branch", in.Head, "--yes"}
	if in.Base != "" {
		args = append(args, "--target-branch", in.Base)
	}
	if in.Draft {
		args = append(args, "--draft")
	}
	stdout, err := forgeCLI(ctx, cwd, "glab", args...)
	if err != nil {
		return nil, err
	}
	m := gitlabMRURL.FindStringSubmatch(stdout)
	if m == nil {
		return nil, errors.New("GitLab merge request was created but no URL was returned by glab")
	}
	n, _ := strconv.Atoi(m[1])
	if pr, err := g.GetPR(ctx, cwd, n); err == nil {
		return pr, nil
	}
	return &protocol.PullRequestInfo{Number: n, Title: in.Title, Body: in.Body, State: "open", URL: m[0], HeadBranch: in.Head, BaseBranch: in.Base, Draft: in.Draft, Forge: "gitlab"}, nil
}

// MergePR refuses unless GitLab reports the MR as directly mergeable (Paseo's assertGitLabDirectMergeReady) and passes --auto-merge=false so a running pipeline cannot turn the merge into a scheduled auto-merge. A headSHA becomes --sha, which GitLab refuses when the source head moved; a rebase merge rewrites the head first, so it relies on the caller's check before merging, as T3 Code's GitLab adapter does.
func (g gitlabForge) MergePR(ctx context.Context, cwd string, number int, method, headSHA string) error {
	ref, err := gitlabNumberArg(number)
	if err != nil {
		return err
	}
	mr, err := g.viewMR(ctx, cwd, ref)
	if err != nil {
		return err
	}
	if mr.MergeWhenPipelineSucceeds {
		return errors.New("direct merge is not available because auto-merge is already enabled")
	}
	if !gitlabMergeReady(*mr) {
		return errors.New("GitLab does not report this merge request as ready for direct merge")
	}
	args := []string{"mr", "merge", ref, "--auto-merge=false", "--yes"}
	switch method {
	case "squash":
		args = append(args, "--squash")
	case "rebase":
		args = append(args, "--rebase")
	}
	if headSHA != "" && method != "rebase" {
		args = append(args, "--sha", headSHA)
	}
	_, err = forgeCLI(ctx, cwd, "glab", args...)
	return err
}

// SetAutoMerge schedules "merge when pipeline succeeds", which needs a running pipeline (otherwise glab merges immediately), and cancels it through the REST endpoint because --auto-merge=false would merge.
func (g gitlabForge) SetAutoMerge(ctx context.Context, cwd string, number int, method string, enabled bool) error {
	ref, err := gitlabNumberArg(number)
	if err != nil {
		return err
	}
	if !enabled {
		_, err := forgeCLI(ctx, cwd, "glab", "api", "--method", "POST", "projects/:fullpath/merge_requests/"+ref+"/cancel_merge_when_pipeline_succeeds")
		return err
	}
	mr, err := g.viewMR(ctx, cwd, ref)
	if err != nil {
		return err
	}
	if mr.MergeWhenPipelineSucceeds {
		return errors.New("auto-merge is already enabled for this merge request")
	}
	if mr.HeadPipeline == nil || !gitlabActivePipelineStatuses[mr.HeadPipeline.Status] {
		return errors.New("GitLab auto-merge requires an in-progress pipeline; without one the merge would run immediately")
	}
	args := []string{"mr", "merge", ref, "--auto-merge", "--yes"}
	switch method {
	case "squash":
		args = append(args, "--squash")
	case "rebase":
		args = append(args, "--rebase")
	}
	_, err = forgeCLI(ctx, cwd, "glab", args...)
	return err
}

func (gitlabForge) ListIssues(ctx context.Context, cwd, state string, limit int) ([]protocol.ForgeIssue, error) {
	// issue list uses -O for JSON (its -F controls detail fields), unlike mr list.
	args := []string{"issue", "list", "-O", "json", "-P", strconv.Itoa(limit)}
	switch state {
	case "closed":
		args = append(args, "--closed")
	case "all":
		args = append(args, "--all")
	}
	var list []gitlabIssue
	if err := forgeCLIJSON(ctx, cwd, "glab", &list, args...); err != nil {
		return nil, err
	}
	out := make([]protocol.ForgeIssue, 0, len(list))
	for _, is := range list {
		out = append(out, is.toIssue())
	}
	return out, nil
}

func (gitlabForge) GetIssue(ctx context.Context, cwd string, number int) (*protocol.ForgeIssue, error) {
	if number <= 0 {
		return nil, errors.New("issue number is required")
	}
	var is gitlabIssue
	if err := forgeCLIJSON(ctx, cwd, "glab", &is, "issue", "view", strconv.Itoa(number), "-F", "json"); err != nil {
		return nil, err
	}
	out := is.toIssue()
	return &out, nil
}
