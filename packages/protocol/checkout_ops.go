package protocol

import "time"

// Checkout operations ported from Paseo's checkout session: merge to/from base, branch rename and validation, commit diffs, live diff subscriptions, PR auto-merge, CI check details, PR review timeline, and the workspace base branch.
const (
	MsgCheckoutMergeToBaseReq      = "checkout_merge_request"
	MsgCheckoutMergeToBaseResp     = "checkout_merge_response"
	MsgCheckoutMergeFromBaseReq    = "checkout_merge_from_base_request"
	MsgCheckoutMergeFromBaseResp   = "checkout_merge_from_base_response"
	MsgCheckoutRenameBranchReq     = "checkout.rename_branch.request"
	MsgCheckoutRenameBranchResp    = "checkout.rename_branch.response"
	MsgValidateBranchReq           = "validate_branch_request"
	MsgValidateBranchResp          = "validate_branch_response"
	MsgCheckoutCommitDiffReq       = "checkout.commits.diff.request"
	MsgCheckoutCommitDiffResp      = "checkout.commits.diff.response"
	MsgCheckoutCommitFileDiffReq   = "checkout.commits.file_diff.request"
	MsgCheckoutCommitFileDiffResp  = "checkout.commits.file_diff.response"
	MsgCheckoutDiffSubscribeReq    = "subscribe_checkout_diff_request"
	MsgCheckoutDiffSubscribeResp   = "subscribe_checkout_diff_response"
	MsgCheckoutDiffUnsubscribeReq  = "unsubscribe_checkout_diff_request"
	MsgCheckoutDiffUnsubscribeResp = "unsubscribe_checkout_diff_response"
	MsgCheckoutDiffUpdateEvent     = "checkout_diff_update"
	MsgCheckoutSetAutoMergeReq     = "checkout.forge.set_auto_merge.request"
	MsgCheckoutSetAutoMergeResp    = "checkout.forge.set_auto_merge.response"
	MsgCheckoutCheckDetailsReq     = "checkout.forge.get_check_details.request"
	MsgCheckoutCheckDetailsResp    = "checkout.forge.get_check_details.response"
	MsgPullRequestTimelineReq      = "pull_request_timeline_request"
	MsgPullRequestTimelineResp     = "pull_request_timeline_response"
	MsgWorkspaceSetBaseBranchReq   = "workspace.base_branch.set.request"
	MsgWorkspaceSetBaseBranchResp  = "workspace.base_branch.set.response"
)

// MaxCheckoutDiffSubscriptionsPerClient caps live diff subscriptions per connection (Paseo TOO_MANY_SUBSCRIPTIONS).
const MaxCheckoutDiffSubscriptionsPerClient = 32

// DiffModeAll compares the merge base with the base branch against the working tree, so committed, staged, unstaged and untracked changes show together (Paseo's "all" compare mode).
const DiffModeAll CheckoutDiffMode = "all"

// DiffModeTurn compares one session turn's start checkpoint (FromRef) with its end checkpoint (ToRef), or with the working tree while the turn runs (ToRef empty). Checkpoints snapshot untracked files too, so the diff holds exactly what changed in the checkout during the turn.
const DiffModeTurn CheckoutDiffMode = "turn"

// PR merge methods accepted by gh and Paseo's checkout_pr_merge_request.
const (
	MergeMethodSquash = "squash"
	MergeMethodMerge  = "merge"
	MergeMethodRebase = "rebase"
)

// CheckoutErrorCode classifies checkout failures the way Paseo's checkout-git-utils does.
type CheckoutErrorCode string

const (
	CheckoutErrNotGitRepo    CheckoutErrorCode = "NOT_GIT_REPO"
	CheckoutErrNotAllowed    CheckoutErrorCode = "NOT_ALLOWED"
	CheckoutErrMergeConflict CheckoutErrorCode = "MERGE_CONFLICT"
	// CheckoutErrCheckpointMissing reports a turn checkpoint the repository no longer holds, such as one recorded before checkpoints were pinned and since garbage-collected.
	CheckoutErrCheckpointMissing CheckoutErrorCode = "CHECKPOINT_MISSING"
	// CheckoutErrCommitHookFailed is a commit stopped by a pre-commit, commit-msg or prepare-commit-msg hook (Orca's commit failure recovery).
	CheckoutErrCommitHookFailed CheckoutErrorCode = "COMMIT_HOOK_FAILED"
	// CheckoutErrPushRejected is a push the remote rejected (non-fast-forward, pre-receive) or a pre-push hook stopped (Orca's push failure recovery).
	CheckoutErrPushRejected CheckoutErrorCode = "PUSH_REJECTED"
	CheckoutErrUnknown      CheckoutErrorCode = "UNKNOWN"
)

// GitOperation names a history operation git pauses on conflicts, detected from MERGE_HEAD, the rebase state directories and CHERRY_PICK_HEAD.
type GitOperation string

const (
	GitOperationMerge      GitOperation = "merge"
	GitOperationRebase     GitOperation = "rebase"
	GitOperationCherryPick GitOperation = "cherry-pick"
)

// CheckoutError is a typed checkout failure. It implements error so the daemon and client can pass it through errors.As.
type CheckoutError struct {
	Code          CheckoutErrorCode `json:"code"`
	Message       string            `json:"message"`
	ConflictFiles []string          `json:"conflictFiles,omitempty"`
	// Operation is the merge, rebase or cherry-pick a MERGE_CONFLICT came from.
	Operation GitOperation `json:"operation,omitempty"`
	// Output is the tail of git's output (hook output included) for COMMIT_HOOK_FAILED and PUSH_REJECTED, cut like a CI log tail.
	Output          string `json:"output,omitempty"`
	OutputTruncated bool   `json:"outputTruncated,omitempty"`
}

func (e *CheckoutError) Error() string { return e.Message }

// CheckoutOpResponse is the shared reply of checkout mutations that may fail with a typed error.
type CheckoutOpResponse struct {
	Cwd           string `json:"cwd"`
	Success       bool   `json:"success"`
	CurrentBranch string `json:"currentBranch,omitempty"`
	OperationCwd  string `json:"operationCwd,omitempty"`
	// BaseBranch is the branch a merge into the base changed.
	BaseBranch string         `json:"baseBranch,omitempty"`
	Error      *CheckoutError `json:"error,omitempty"`
}

// MergeToBaseRequest merges the checkout's branch into its base branch locally.
type MergeToBaseRequest struct {
	Cwd                string `json:"cwd"`
	BaseRef            string `json:"baseRef,omitempty"`
	Strategy           string `json:"strategy,omitempty"` // "merge" | "squash"
	RequireCleanTarget bool   `json:"requireCleanTarget,omitempty"`
	CommitMessage      string `json:"commitMessage,omitempty"`
}

// CheckoutCommitsRequest asks for commits of Cwd's history, newest first. Skip leaves out the first ones, for the next page. AllBranches lists the commits of every local and remote branch instead of only those of the checked-out one; older daemons ignore both.
type CheckoutCommitsRequest struct {
	Cwd         string `json:"cwd"`
	Limit       int    `json:"limit"`
	Skip        int    `json:"skip,omitempty"`
	AllBranches bool   `json:"allBranches,omitempty"`
}

// CheckoutFetchUpstreamRequest asks for a fetch of the branch that Cwd's branch pulls from.
type CheckoutFetchUpstreamRequest struct {
	Cwd string `json:"cwd"`
}

// CheckoutFetchUpstreamResponse says whether the fetch found anything new.
type CheckoutFetchUpstreamResponse struct {
	Moved bool `json:"moved"`
	// Skipped says why nothing was fetched (FetchSkipped* constants); empty when the remote was asked.
	Skipped string `json:"skipped,omitempty"`
}

// Why a CheckoutFetchUpstreamRequest fetched nothing.
const (
	FetchSkippedRecent     = "recent"
	FetchSkippedNoUpstream = "no_upstream"
	FetchSkippedDetached   = "detached"
	FetchSkippedNotGitRepo = "not_git_repo"
)

// MergeFromBaseRequest merges the base branch (local or origin, whichever is further ahead) into the checkout's branch.
type MergeFromBaseRequest struct {
	Cwd     string `json:"cwd"`
	BaseRef string `json:"baseRef,omitempty"`
	// RequireCleanTarget defaults to true when omitted, as in Paseo.
	RequireCleanTarget *bool `json:"requireCleanTarget,omitempty"`
}

type RenameBranchRequest struct {
	Cwd    string `json:"cwd"`
	Branch string `json:"branch"`
}

type ValidateBranchRequest struct {
	Cwd        string `json:"cwd"`
	BranchName string `json:"branchName"`
}

type ValidateBranchResponse struct {
	Exists      bool   `json:"exists"`
	ResolvedRef string `json:"resolvedRef,omitempty"`
	IsRemote    bool   `json:"isRemote,omitempty"`
	// Commit is what a local branch points at.
	Commit string `json:"commit,omitempty"`
	Error  string `json:"error,omitempty"`
}

// CommitDiffRequest asks for the changes one commit introduced, compared with its first parent. Path narrows it to one file.
type CommitDiffRequest struct {
	Cwd  string `json:"cwd"`
	Sha  string `json:"sha"`
	Path string `json:"path,omitempty"`
	// OldPath is the earlier path of a renamed Path; without it git shows the file as added.
	OldPath string `json:"oldPath,omitempty"`
}

type CommitDiffResponse struct {
	Cwd       string             `json:"cwd"`
	Sha       string             `json:"sha"`
	Subject   string             `json:"subject,omitempty"`
	Files     []CheckoutDiffFile `json:"files"`
	Patch     string             `json:"patch,omitempty"`
	Truncated bool               `json:"truncated,omitempty"`
}

// CheckoutDiffSubscribeRequest starts a live diff subscription; the daemon pushes MsgCheckoutDiffUpdateEvent whenever the result changes.
type CheckoutDiffSubscribeRequest struct {
	SubscriptionID   string           `json:"subscriptionId,omitempty"`
	Cwd              string           `json:"cwd"`
	Mode             CheckoutDiffMode `json:"mode"`
	BaseRef          string           `json:"baseRef,omitempty"`
	IgnoreWhitespace bool             `json:"ignoreWhitespace,omitempty"`
	// FromRef and ToRef select the checkpoints of a DiffModeTurn diff.
	FromRef string `json:"fromRef,omitempty"`
	ToRef   string `json:"toRef,omitempty"`
	// ChangesOnly leaves the files out of every diff sent: the client only wants to know that the diff changed. Daemons that advertise ServerFeatures.GitHost know it.
	ChangesOnly bool `json:"changesOnly,omitempty"`
}

type CheckoutDiffSubscribeResponse struct {
	SubscriptionID string               `json:"subscriptionId"`
	Diff           CheckoutDiffResponse `json:"diff"`
}

type CheckoutDiffUpdate struct {
	SubscriptionID string               `json:"subscriptionId"`
	Diff           CheckoutDiffResponse `json:"diff"`
}

type SetAutoMergeRequest struct {
	Cwd         string `json:"cwd"`
	Number      int    `json:"number,omitempty"`
	Enabled     bool   `json:"enabled"`
	MergeMethod string `json:"mergeMethod,omitempty"`
}

type SetAutoMergeResponse struct {
	Cwd     string `json:"cwd"`
	Enabled bool   `json:"enabled"`
}

// CheckDetailsRequest addresses a CI check by its details URL (GitHub Actions run/job URL) or by run and job ids.
type CheckDetailsRequest struct {
	Cwd           string `json:"cwd"`
	Name          string `json:"name,omitempty"`
	URL           string `json:"url,omitempty"`
	WorkflowRunID int64  `json:"workflowRunId,omitempty"`
	JobID         int64  `json:"jobId,omitempty"`
	// TailLines is how many trailing log lines to keep per failed job; zero keeps the default 200.
	TailLines int `json:"tailLines,omitempty"`
}

type CheckFailedJob struct {
	JobID        int64  `json:"jobId"`
	Name         string `json:"name"`
	Status       string `json:"status,omitempty"`
	Conclusion   string `json:"conclusion,omitempty"`
	URL          string `json:"url,omitempty"`
	LogTail      string `json:"logTail,omitempty"`
	LogTruncated bool   `json:"logTruncated,omitempty"`
}

type CheckDetails struct {
	Name          string           `json:"name"`
	Status        string           `json:"status,omitempty"`
	Conclusion    string           `json:"conclusion,omitempty"`
	URL           string           `json:"url,omitempty"`
	WorkflowRunID int64            `json:"workflowRunId,omitempty"`
	FailedJobs    []CheckFailedJob `json:"failedJobs,omitempty"`
	Truncated     bool             `json:"truncated,omitempty"`
}

type PullRequestTimelineRequest struct {
	Cwd    string `json:"cwd"`
	Number int    `json:"prNumber"`
}

// PullRequestTimelineItem is one review or comment on a pull request.
type PullRequestTimelineItem struct {
	Kind      string    `json:"kind"` // "review" | "comment"
	Author    string    `json:"author,omitempty"`
	State     string    `json:"state,omitempty"` // review state: approved | changes_requested | commented | dismissed
	Body      string    `json:"body,omitempty"`
	URL       string    `json:"url,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

type PullRequestTimelineResponse struct {
	Cwd    string                    `json:"cwd"`
	Number int                       `json:"prNumber"`
	Items  []PullRequestTimelineItem `json:"items"`
}

type WorkspaceSetBaseBranchRequest struct {
	WorkspaceID string `json:"workspaceId"`
	BaseRef     string `json:"baseRef"`
}

type WorkspaceSetBaseBranchResponse struct {
	Accepted  bool      `json:"accepted"`
	BaseRef   string    `json:"baseRef,omitempty"`
	Error     string    `json:"error,omitempty"`
	Workspace Workspace `json:"workspace"`
}
