package hosting

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-onegit/gitview/host"
)

var (
	// ErrCLIUnavailable indicates that the provider's CLI tool is not installed
	// or that the provider relies on web URL fallback instead of a CLI.
	ErrCLIUnavailable = errors.New("hosting CLI is not available")

	// ErrInvalidPRNumber indicates a non-positive pull or merge request number.
	ErrInvalidPRNumber = errors.New("pull request number must be positive")
)

// PRState is the lifecycle state of a pull or merge request.
type PRState string

const (
	PRStateOpen   PRState = "open"
	PRStateClosed PRState = "closed"
	PRStateMerged PRState = "merged"
	PRStateDraft  PRState = "draft"
)

// ReviewDecision summarizes the review approval state of a pull request.
type ReviewDecision string

const (
	ReviewNone             ReviewDecision = ""
	ReviewApproved         ReviewDecision = "approved"
	ReviewChangesRequested ReviewDecision = "changes_requested"
	ReviewRequired         ReviewDecision = "review_required"
)

// ChecksStatus summarizes CI / status check results on a pull request.
type ChecksStatus string

const (
	ChecksNone    ChecksStatus = ""
	ChecksPending ChecksStatus = "pending"
	ChecksSuccess ChecksStatus = "success"
	ChecksFailure ChecksStatus = "failure"
)

// PullRequest describes a pull request or merge request from a hosting provider.
type PullRequest struct {
	Number         int            `json:"number"`
	Title          string         `json:"title"`
	Author         string         `json:"author"`
	State          PRState        `json:"state"`
	HeadBranch     string         `json:"headBranch"`
	BaseBranch     string         `json:"baseBranch"`
	URL            string         `json:"url"`
	UpdatedAt      time.Time      `json:"updatedAt"`
	IsDraft        bool           `json:"isDraft"`
	ReviewDecision ReviewDecision `json:"reviewDecision"`
	ChecksStatus   ChecksStatus   `json:"checksStatus"`
}

// ListPRsOptions configures listing pull or merge requests.
type ListPRsOptions struct {
	// State filters by "open" (default when empty), "closed", "merged", or "all".
	State string
	// Limit caps the number of returned items (default 30 when <= 0).
	Limit int
}

// CreatePROptions configures creating a new pull or merge request.
type CreatePROptions struct {
	Title      string
	Body       string
	BaseBranch string
	HeadBranch string
	Draft      bool
}

// Client interacts with a repository's hosting provider for pull/merge requests.
type Client interface {
	// Repo returns the parsed repository reference.
	Repo() RepoRef
	// Available reports whether the provider's CLI tool is installed.
	Available() bool
	// ListPRs lists pull or merge requests via the provider CLI, or returns
	// ErrCLIUnavailable when the CLI is absent or unsupported.
	ListPRs(ctx context.Context, repoDir string, opts ListPRsOptions) ([]PullRequest, error)
	// ViewPR fetches details for a single pull or merge request by number.
	ViewPR(ctx context.Context, repoDir string, number int) (PullRequest, error)
	// CreatePR creates a pull or merge request via the provider CLI, or returns
	// ErrCLIUnavailable so callers can fall back to CreatePRURL.
	CreatePR(ctx context.Context, repoDir string, opts CreatePROptions) (PullRequest, error)
	// ListPRsURL returns the web URL listing pull or merge requests.
	ListPRsURL() string
	// CreatePRURL returns the web URL to create a pull or merge request.
	CreatePRURL(base, head string) string
}

// Runner abstracts locating and executing external hosting CLIs (gh, glab) so
// callers and tests can inject mock implementations without hitting the network.
type Runner interface {
	// LookPath finds executable name on PATH and standard fallback directories.
	// It returns an empty string when not found.
	LookPath(name string) string
	// Run executes bin with args in dir and returns stdout.
	Run(ctx context.Context, dir, bin string, args ...string) ([]byte, error)
}

// defaultCLITimeout is applied to CLI calls when the caller's context has no deadline.
const defaultCLITimeout = 30 * time.Second

// HostRunner runs hosting CLIs on Host, or on the local machine when Host
// is nil, without interactive prompts.
type HostRunner struct {
	Host host.Host
	// Timeout is used when ctx has no deadline; defaults to defaultCLITimeout.
	Timeout time.Duration
}

// LookPath returns the path of the host's executable name, or empty if
// absent.
func (r HostRunner) LookPath(name string) string {
	if name == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultCLITimeout)
	defer cancel()
	p, err := host.Or(r.Host).LookPath(ctx, name)
	if err != nil {
		return ""
	}
	return p
}

// Run executes bin with args in dir, disabling interactive CLI prompts.
func (r HostRunner) Run(ctx context.Context, dir, bin string, args ...string) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		timeout := r.Timeout
		if timeout <= 0 {
			timeout = defaultCLITimeout
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	var stdout, stderr bytes.Buffer
	err := host.Run(ctx, r.Host, host.Command{Name: bin, Args: args, Dir: dir, Env: []string{
		"GH_PROMPT_DISABLED=1",
		"GLAB_NO_PROMPT=1",
		"GIT_TERMINAL_PROMPT=0",
		"NO_COLOR=1",
	}, Stdout: &stdout, Stderr: &stderr})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// NewClient constructs a hosting Client for repo using runner. When runner is
// nil, a HostRunner runs the CLIs on the local machine.
func NewClient(repo RepoRef, runner Runner) Client {
	if runner == nil {
		runner = HostRunner{}
	}
	switch repo.Provider {
	case ProviderGitHub:
		return &githubClient{repo: repo, runner: runner}
	case ProviderGitLab:
		return &gitlabClient{repo: repo, runner: runner}
	default:
		return &webFallbackClient{repo: repo}
	}
}

// PRCheckoutRef returns the remote Git ref to fetch in order to check out pull
// or merge request number locally (e.g. "refs/pull/42/head" for GitHub,
// "refs/merge-requests/42/head" for GitLab). Returns an empty string when
// number <= 0 or provider is unsupported.
func PRCheckoutRef(provider Provider, number int) string {
	if number <= 0 {
		return ""
	}
	switch provider {
	case ProviderGitHub:
		return fmt.Sprintf("refs/pull/%d/head", number)
	case ProviderGitLab:
		return fmt.Sprintf("refs/merge-requests/%d/head", number)
	case ProviderBitbucket:
		// Standard Bitbucket Server/Data Center pull request ref.
		return fmt.Sprintf("refs/pull-requests/%d/from", number)
	case ProviderAzureDevOps:
		return fmt.Sprintf("refs/pull/%d/merge", number)
	default:
		return ""
	}
}

// --- GitHub client (gh CLI) ---

const ghPRJSONFields = "number,title,author,state,headRefName,baseRefName,url,updatedAt,isDraft,reviewDecision,statusCheckRollup"

type githubClient struct {
	repo   RepoRef
	runner Runner
}

func (c *githubClient) Repo() RepoRef   { return c.repo }
func (c *githubClient) Available() bool { return c.runner.LookPath("gh") != "" }
func (c *githubClient) ListPRsURL() string {
	return c.repo.ListPRsURL()
}
func (c *githubClient) CreatePRURL(base, head string) string {
	return c.repo.ComparePRURL(base, head)
}

func (c *githubClient) repoSpec() string {
	if c.repo.Owner == "" || c.repo.Name == "" {
		return ""
	}
	if c.repo.Host != "" && !strings.EqualFold(c.repo.Host, "github.com") {
		return c.repo.Host + "/" + c.repo.Owner + "/" + c.repo.Name
	}
	return c.repo.Owner + "/" + c.repo.Name
}

func (c *githubClient) ListPRs(ctx context.Context, repoDir string, opts ListPRsOptions) ([]PullRequest, error) {
	bin := c.runner.LookPath("gh")
	if bin == "" {
		return nil, ErrCLIUnavailable
	}
	state := normalizeListState(opts.State)
	limit := opts.Limit
	if limit <= 0 {
		limit = 30
	}
	args := []string{"pr", "list"}
	if spec := c.repoSpec(); spec != "" {
		args = append(args, "--repo", spec)
	}
	args = append(args,
		"--state", state,
		"--limit", strconv.Itoa(limit),
		"--json", ghPRJSONFields,
	)

	out, err := c.runner.Run(ctx, repoDir, bin, args...)
	if err != nil {
		return nil, err
	}
	return parseGitHubPRList(out)
}

func (c *githubClient) ViewPR(ctx context.Context, repoDir string, number int) (PullRequest, error) {
	if number <= 0 {
		return PullRequest{}, ErrInvalidPRNumber
	}
	bin := c.runner.LookPath("gh")
	if bin == "" {
		return PullRequest{}, ErrCLIUnavailable
	}
	args := []string{"pr", "view", strconv.Itoa(number)}
	if spec := c.repoSpec(); spec != "" {
		args = append(args, "--repo", spec)
	}
	args = append(args, "--json", ghPRJSONFields)

	out, err := c.runner.Run(ctx, repoDir, bin, args...)
	if err != nil {
		return PullRequest{}, err
	}
	return parseGitHubPR(out)
}

func (c *githubClient) CreatePR(ctx context.Context, repoDir string, opts CreatePROptions) (PullRequest, error) {
	bin := c.runner.LookPath("gh")
	if bin == "" {
		return PullRequest{}, ErrCLIUnavailable
	}
	args := []string{"pr", "create"}
	if spec := c.repoSpec(); spec != "" {
		args = append(args, "--repo", spec)
	}
	args = append(args, "--title", opts.Title, "--body", opts.Body)
	if opts.BaseBranch != "" {
		args = append(args, "--base", opts.BaseBranch)
	}
	if opts.HeadBranch != "" {
		args = append(args, "--head", opts.HeadBranch)
	}
	if opts.Draft {
		args = append(args, "--draft")
	}

	out, err := c.runner.Run(ctx, repoDir, bin, args...)
	if err != nil {
		return PullRequest{}, err
	}
	prURL := extractLastURL(string(out))
	state := PRStateOpen
	if opts.Draft {
		state = PRStateDraft
	}
	return PullRequest{
		Number:     extractTrailingNumber(prURL),
		Title:      opts.Title,
		State:      state,
		HeadBranch: opts.HeadBranch,
		BaseBranch: opts.BaseBranch,
		URL:        prURL,
		IsDraft:    opts.Draft,
	}, nil
}

type ghPRPayload struct {
	Number            int                  `json:"number"`
	Title             string               `json:"title"`
	Author            ghAuthorPayload      `json:"author"`
	State             string               `json:"state"`
	HeadRefName       string               `json:"headRefName"`
	BaseRefName       string               `json:"baseRefName"`
	URL               string               `json:"url"`
	UpdatedAt         time.Time            `json:"updatedAt"`
	IsDraft           bool                 `json:"isDraft"`
	ReviewDecision    string               `json:"reviewDecision"`
	StatusCheckRollup []ghStatusCheckEntry `json:"statusCheckRollup"`
}

type ghAuthorPayload struct {
	Login string `json:"login"`
	Name  string `json:"name"`
}

type ghStatusCheckEntry struct {
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

func parseGitHubPRList(data []byte) ([]PullRequest, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var raw []ghPRPayload
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, fmt.Errorf("parse GitHub pull requests: %w", err)
	}
	prs := make([]PullRequest, 0, len(raw))
	for _, item := range raw {
		prs = append(prs, item.toPullRequest())
	}
	return prs, nil
}

func parseGitHubPR(data []byte) (PullRequest, error) {
	var raw ghPRPayload
	if err := json.Unmarshal(bytes.TrimSpace(data), &raw); err != nil {
		return PullRequest{}, fmt.Errorf("parse GitHub pull request: %w", err)
	}
	return raw.toPullRequest(), nil
}

func (p ghPRPayload) toPullRequest() PullRequest {
	author := p.Author.Login
	if author == "" {
		author = p.Author.Name
	}
	state := parseGHState(p.State, p.IsDraft)
	return PullRequest{
		Number:         p.Number,
		Title:          p.Title,
		Author:         author,
		State:          state,
		HeadBranch:     p.HeadRefName,
		BaseBranch:     p.BaseRefName,
		URL:            p.URL,
		UpdatedAt:      p.UpdatedAt,
		IsDraft:        p.IsDraft,
		ReviewDecision: parseGHReviewDecision(p.ReviewDecision),
		ChecksStatus:   summarizeGHChecks(p.StatusCheckRollup),
	}
}

func parseGHState(state string, draft bool) PRState {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "MERGED":
		return PRStateMerged
	case "CLOSED":
		return PRStateClosed
	case "OPEN":
		if draft {
			return PRStateDraft
		}
		return PRStateOpen
	default:
		if draft {
			return PRStateDraft
		}
		return PRStateOpen
	}
}

func parseGHReviewDecision(decision string) ReviewDecision {
	switch strings.ToUpper(strings.TrimSpace(decision)) {
	case "APPROVED":
		return ReviewApproved
	case "CHANGES_REQUESTED":
		return ReviewChangesRequested
	case "REVIEW_REQUIRED":
		return ReviewRequired
	default:
		return ReviewNone
	}
}

func summarizeGHChecks(entries []ghStatusCheckEntry) ChecksStatus {
	if len(entries) == 0 {
		return ChecksNone
	}
	var hasPending, hasSuccess bool
	for _, e := range entries {
		conclusion := strings.ToUpper(strings.TrimSpace(e.Conclusion))
		status := strings.ToUpper(strings.TrimSpace(e.Status))
		state := strings.ToUpper(strings.TrimSpace(e.State))

		switch conclusion {
		case "FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE", "STALE":
			return ChecksFailure
		case "SUCCESS", "NEUTRAL", "SKIPPED":
			hasSuccess = true
			continue
		}

		if conclusion == "" && status != "" {
			switch status {
			case "QUEUED", "IN_PROGRESS", "WAITING", "PENDING", "REQUESTED":
				hasPending = true
				continue
			case "COMPLETED":
				hasSuccess = true
				continue
			}
		}

		switch state {
		case "FAILURE", "ERROR":
			return ChecksFailure
		case "PENDING", "EXPECTED":
			hasPending = true
		case "SUCCESS":
			hasSuccess = true
		}
	}
	if hasPending {
		return ChecksPending
	}
	if hasSuccess {
		return ChecksSuccess
	}
	return ChecksNone
}

// --- GitLab client (glab CLI with web fallback) ---

type gitlabClient struct {
	repo   RepoRef
	runner Runner
}

func (c *gitlabClient) Repo() RepoRef   { return c.repo }
func (c *gitlabClient) Available() bool { return c.runner.LookPath("glab") != "" }
func (c *gitlabClient) ListPRsURL() string {
	return c.repo.ListPRsURL()
}
func (c *gitlabClient) CreatePRURL(base, head string) string {
	return c.repo.ComparePRURL(base, head)
}

func (c *gitlabClient) repoSpec() string {
	if c.repo.Owner == "" || c.repo.Name == "" {
		return ""
	}
	if c.repo.Host != "" && !strings.EqualFold(c.repo.Host, "gitlab.com") {
		return c.repo.Host + "/" + c.repo.Owner + "/" + c.repo.Name
	}
	return c.repo.Owner + "/" + c.repo.Name
}

func (c *gitlabClient) ListPRs(ctx context.Context, repoDir string, opts ListPRsOptions) ([]PullRequest, error) {
	bin := c.runner.LookPath("glab")
	if bin == "" {
		return nil, ErrCLIUnavailable
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 30
	}
	args := []string{"mr", "list", "--output", "json", "--per-page", strconv.Itoa(limit)}
	if spec := c.repoSpec(); spec != "" {
		args = append(args, "--repo", spec)
	}
	switch normalizeListState(opts.State) {
	case "closed":
		args = append(args, "--closed")
	case "merged":
		args = append(args, "--merged")
	case "all":
		args = append(args, "--all")
	}

	out, err := c.runner.Run(ctx, repoDir, bin, args...)
	if err != nil {
		return nil, err
	}
	return parseGitLabMRList(out)
}

func (c *gitlabClient) ViewPR(ctx context.Context, repoDir string, number int) (PullRequest, error) {
	if number <= 0 {
		return PullRequest{}, ErrInvalidPRNumber
	}
	bin := c.runner.LookPath("glab")
	if bin == "" {
		return PullRequest{}, ErrCLIUnavailable
	}
	args := []string{"mr", "view", strconv.Itoa(number), "--output", "json"}
	if spec := c.repoSpec(); spec != "" {
		args = append(args, "--repo", spec)
	}
	out, err := c.runner.Run(ctx, repoDir, bin, args...)
	if err != nil {
		return PullRequest{}, err
	}
	return parseGitLabMR(out)
}

func (c *gitlabClient) CreatePR(ctx context.Context, repoDir string, opts CreatePROptions) (PullRequest, error) {
	bin := c.runner.LookPath("glab")
	if bin == "" {
		return PullRequest{}, ErrCLIUnavailable
	}
	args := []string{"mr", "create", "--yes", "--title", opts.Title, "--description", opts.Body}
	if spec := c.repoSpec(); spec != "" {
		args = append(args, "--repo", spec)
	}
	if opts.BaseBranch != "" {
		args = append(args, "--target-branch", opts.BaseBranch)
	}
	if opts.HeadBranch != "" {
		args = append(args, "--source-branch", opts.HeadBranch)
	}
	if opts.Draft {
		args = append(args, "--draft")
	}

	out, err := c.runner.Run(ctx, repoDir, bin, args...)
	if err != nil {
		return PullRequest{}, err
	}
	mrURL := extractLastURL(string(out))
	state := PRStateOpen
	if opts.Draft {
		state = PRStateDraft
	}
	return PullRequest{
		Number:     extractTrailingNumber(mrURL),
		Title:      opts.Title,
		State:      state,
		HeadBranch: opts.HeadBranch,
		BaseBranch: opts.BaseBranch,
		URL:        mrURL,
		IsDraft:    opts.Draft,
	}, nil
}

type glabMRPayload struct {
	IID                 int               `json:"iid"`
	Title               string            `json:"title"`
	Author              glabAuthorPayload `json:"author"`
	State               string            `json:"state"`
	SourceBranch        string            `json:"source_branch"`
	TargetBranch        string            `json:"target_branch"`
	WebURL              string            `json:"web_url"`
	UpdatedAt           time.Time         `json:"updated_at"`
	Draft               bool              `json:"draft"`
	WorkInProgress      bool              `json:"work_in_progress"`
	Approved            bool              `json:"approved"`
	DetailedMergeStatus string            `json:"detailed_merge_status"`
	HeadPipeline        *glabPipeline     `json:"head_pipeline"`
	Pipeline            *glabPipeline     `json:"pipeline"`
}

type glabAuthorPayload struct {
	Username string `json:"username"`
	Name     string `json:"name"`
}

type glabPipeline struct {
	Status string `json:"status"`
}

func parseGitLabMRList(data []byte) ([]PullRequest, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var raw []glabMRPayload
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, fmt.Errorf("parse GitLab merge requests: %w", err)
	}
	mrs := make([]PullRequest, 0, len(raw))
	for _, item := range raw {
		mrs = append(mrs, item.toPullRequest())
	}
	return mrs, nil
}

func parseGitLabMR(data []byte) (PullRequest, error) {
	var raw glabMRPayload
	if err := json.Unmarshal(bytes.TrimSpace(data), &raw); err != nil {
		return PullRequest{}, fmt.Errorf("parse GitLab merge request: %w", err)
	}
	return raw.toPullRequest(), nil
}

func (p glabMRPayload) toPullRequest() PullRequest {
	author := p.Author.Username
	if author == "" {
		author = p.Author.Name
	}
	isDraft := p.Draft || p.WorkInProgress
	state := parseGLState(p.State, isDraft)

	pipeline := p.HeadPipeline
	if pipeline == nil {
		pipeline = p.Pipeline
	}
	var checks ChecksStatus
	if pipeline != nil {
		checks = parseGLPipelineStatus(pipeline.Status)
	}

	var review ReviewDecision
	switch {
	case p.Approved:
		review = ReviewApproved
	case strings.EqualFold(p.DetailedMergeStatus, "requested_changes"):
		review = ReviewChangesRequested
	case strings.EqualFold(p.DetailedMergeStatus, "not_approved"):
		review = ReviewRequired
	}

	return PullRequest{
		Number:         p.IID,
		Title:          p.Title,
		Author:         author,
		State:          state,
		HeadBranch:     p.SourceBranch,
		BaseBranch:     p.TargetBranch,
		URL:            p.WebURL,
		UpdatedAt:      p.UpdatedAt,
		IsDraft:        isDraft,
		ReviewDecision: review,
		ChecksStatus:   checks,
	}
}

func parseGLState(state string, draft bool) PRState {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "merged":
		return PRStateMerged
	case "closed":
		return PRStateClosed
	default:
		if draft {
			return PRStateDraft
		}
		return PRStateOpen
	}
}

func parseGLPipelineStatus(status string) ChecksStatus {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success":
		return ChecksSuccess
	case "failed", "canceled", "cancelled":
		return ChecksFailure
	case "running", "pending", "created", "waiting_for_resource", "preparing", "manual", "scheduled":
		return ChecksPending
	default:
		return ChecksNone
	}
}

// --- Web fallback client (Bitbucket, Azure DevOps, generic) ---

type webFallbackClient struct {
	repo RepoRef
}

func (c *webFallbackClient) Repo() RepoRef   { return c.repo }
func (c *webFallbackClient) Available() bool { return false }
func (c *webFallbackClient) ListPRs(context.Context, string, ListPRsOptions) ([]PullRequest, error) {
	return nil, ErrCLIUnavailable
}
func (c *webFallbackClient) ViewPR(_ context.Context, _ string, number int) (PullRequest, error) {
	if number <= 0 {
		return PullRequest{}, ErrInvalidPRNumber
	}
	return PullRequest{}, ErrCLIUnavailable
}
func (c *webFallbackClient) CreatePR(context.Context, string, CreatePROptions) (PullRequest, error) {
	return PullRequest{}, ErrCLIUnavailable
}
func (c *webFallbackClient) ListPRsURL() string {
	return c.repo.ListPRsURL()
}
func (c *webFallbackClient) CreatePRURL(base, head string) string {
	return c.repo.ComparePRURL(base, head)
}

// --- Shared helpers ---

func normalizeListState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "closed":
		return "closed"
	case "merged":
		return "merged"
	case "all":
		return "all"
	default:
		return "open"
	}
}

func extractLastURL(output string) string {
	var found string
	for _, field := range strings.Fields(output) {
		if strings.HasPrefix(field, "https://") || strings.HasPrefix(field, "http://") {
			found = field
		}
	}
	return found
}

func extractTrailingNumber(rawURL string) int {
	rawURL = strings.TrimRight(rawURL, "/")
	i := strings.LastIndex(rawURL, "/")
	if i < 0 || i+1 >= len(rawURL) {
		return 0
	}
	n, err := strconv.Atoi(rawURL[i+1:])
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
