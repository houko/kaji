package protocol

import "time"

// Change request (pull request / merge request) messages: worktree checkout from a PR, the untrusted-automation gate, PR activity timelines, and session PR watches.
const (
	MsgWorkspaceTrustReq          = "workspace.trust.request"
	MsgWorkspaceTrustResp         = "workspace.trust.response"
	MsgForgePRTimelineReq         = "checkout.forge.pr.timeline.request"
	MsgForgePRTimelineResp        = "checkout.forge.pr.timeline.response"
	MsgChangeRequestSubscribeReq  = "change_request.subscribe.request"
	MsgChangeRequestSubscribeResp = "change_request.subscribe.response"
	MsgChangeRequestUnsubReq      = "change_request.unsubscribe.request"
	MsgChangeRequestUnsubResp     = "change_request.unsubscribe.response"
	MsgChangeRequestWatchListReq  = "change_request.watch.list.request"
	MsgChangeRequestWatchListResp = "change_request.watch.list.response"
	// MsgChangeRequestWatchesEvent carries every PR watch ([]ChangeRequestWatch) whenever one starts, ends or its PR changes state.
	MsgChangeRequestWatchesEvent = "change_request.watches.updated"
	MsgWorktreeArchiveReq        = "worktree.archive.request"
	MsgWorktreeArchiveResp       = "worktree.archive.response"
)

// AttachmentPRContext is the SessionAttachment type of a pull request comment, review thread or check added to chat; its Data is the text the session reads.
const AttachmentPRContext = "pr_context"

// Worktree creation actions, mirroring Paseo's branch-off / checkout intents.
const (
	WorktreeActionBranchOff = "branch-off"
	WorktreeActionCheckout  = "checkout"
)

// ChangeRequestCheckoutSource names a change request whose head a new worktree starts from.
type ChangeRequestCheckoutSource struct {
	Kind   string `json:"kind"`            // "change_request"
	Forge  string `json:"forge,omitempty"` // "github"; empty also checks out what gh cannot look up, such as a merge request, as untrusted
	Number int    `json:"number"`
}

// UntrustedWorkspaceSource marks a checkout whose code came from outside the repository (a fork's PR); setup hooks and scripts stay blocked until the user allows them.
type UntrustedWorkspaceSource struct {
	Kind           string `json:"kind"` // "change_request"
	Forge          string `json:"forge"`
	Number         int    `json:"number"`
	HeadRepository string `json:"headRepository"`
}

// WorktreeCreateRequest is the payload of MsgWorktreeCreateReq. The legacy fields (repoRoot, branch, baseBranch, targetDir) keep working; action, refName and checkoutSource select the Paseo creation modes.
type WorktreeCreateRequest struct {
	RepoRoot       string                       `json:"repoRoot"`
	Branch         string                       `json:"branch,omitempty"`
	BaseBranch     string                       `json:"baseBranch,omitempty"`
	TargetDir      string                       `json:"targetDir,omitempty"`
	Action         string                       `json:"action,omitempty"`
	RefName        string                       `json:"refName,omitempty"`
	CheckoutSource *ChangeRequestCheckoutSource `json:"checkoutSource,omitempty"`
}

// WorktreeCreateResult describes a worktree the daemon created.
type WorktreeCreateResult struct {
	Path            string                    `json:"path"`
	Branch          string                    `json:"branch"`
	BaseBranch      string                    `json:"baseBranch,omitempty"`
	UntrustedSource *UntrustedWorkspaceSource `json:"untrustedSource,omitempty"`
}

// WorktreeArchiveRequest removes a worktree's directory while keeping its branch; a dirty worktree is refused unless Force is set.
type WorktreeArchiveRequest struct {
	RepoRoot string `json:"repoRoot"`
	Name     string `json:"name"` // worktree path, directory name, or branch
	Force    bool   `json:"force,omitempty"`
}

// WorktreeArchiveResult reports what an archive removed and what it kept.
type WorktreeArchiveResult struct {
	Path               string   `json:"path"`
	Branch             string   `json:"branch,omitempty"`
	RemovedDirectory   bool     `json:"removedDirectory"`
	ArchivedWorkspaces []string `json:"archivedWorkspaces,omitempty"`
	// ErrorCode is ArchiveErrAtRiskLocalFiles when the archive was refused because the worktree holds local files that exist nowhere else; LocalFiles lists them.
	ErrorCode  string            `json:"errorCode,omitempty"`
	LocalFiles *AtRiskLocalFiles `json:"localFiles,omitempty"`
}

// PRTimelineItem is one review, issue comment, or inline review comment on a pull request.
type PRTimelineItem struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"` // "review" | "comment" | "review_comment"
	Author      string    `json:"author"`
	Body        string    `json:"body,omitempty"`
	URL         string    `json:"url,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	ReviewState string    `json:"reviewState,omitempty"` // "approved" | "changes_requested" | "commented" | "dismissed"
	ReviewID    string    `json:"reviewId,omitempty"`
	ThreadID    string    `json:"threadId,omitempty"`
	Path        string    `json:"path,omitempty"`
	Line        int       `json:"line,omitempty"`
	StartLine   int       `json:"startLine,omitempty"`
	IsResolved  bool      `json:"isResolved,omitempty"`
	IsOutdated  bool      `json:"isOutdated,omitempty"`
}

// PRTimeline is the activity of one pull request in chronological order.
type PRTimeline struct {
	Number         int              `json:"number"`
	ReviewDecision string           `json:"reviewDecision,omitempty"`
	Items          []PRTimelineItem `json:"items"`
}

// PRThread groups the inline comments of one review thread (root comment plus replies).
type PRThread struct {
	ID         string           `json:"id"`
	Path       string           `json:"path,omitempty"`
	Line       int              `json:"line,omitempty"`
	StartLine  int              `json:"startLine,omitempty"`
	IsResolved bool             `json:"isResolved,omitempty"`
	IsOutdated bool             `json:"isOutdated,omitempty"`
	Comments   []PRTimelineItem `json:"comments"`
}

// PRTimelineEntry is one row of the nested GitHub-style timeline: a standalone comment or review, a review with the threads submitted with it, or a thread on its own.
type PRTimelineEntry struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"` // "single" | "review" | "thread"
	Item    *PRTimelineItem `json:"item,omitempty"`
	Threads []PRThread      `json:"threads,omitempty"`
	Thread  *PRThread       `json:"thread,omitempty"`
}

// BuildPRTimeline groups inline comments into threads (placed at their first comment's position) and nests each thread under the review its root comment was submitted with, as Paseo's pull-request-panel/timeline.ts does.
func BuildPRTimeline(items []PRTimelineItem) []PRTimelineEntry {
	var entries []PRTimelineEntry
	threadIndex := make(map[string]int)
	for _, it := range items {
		item := it
		if item.ThreadID == "" {
			entries = append(entries, PRTimelineEntry{ID: item.ID, Kind: "single", Item: &item})
			continue
		}
		if idx, ok := threadIndex[item.ThreadID]; ok {
			entries[idx].Thread.Comments = append(entries[idx].Thread.Comments, item)
			continue
		}
		threadIndex[item.ThreadID] = len(entries)
		entries = append(entries, PRTimelineEntry{
			ID:   "thread:" + item.ThreadID,
			Kind: "thread",
			Thread: &PRThread{
				ID:         item.ThreadID,
				Path:       item.Path,
				Line:       item.Line,
				StartLine:  item.StartLine,
				IsResolved: item.IsResolved,
				IsOutdated: item.IsOutdated,
				Comments:   []PRTimelineItem{item},
			},
		})
	}

	reviewIDs := make(map[string]bool)
	for _, e := range entries {
		if e.Kind == "single" && e.Item.Kind == "review" {
			reviewIDs[e.Item.ID] = true
		}
	}
	nested := make(map[string][]PRThread)
	nestedThread := make(map[string]bool)
	for _, e := range entries {
		if e.Kind != "thread" {
			continue
		}
		reviewID := e.Thread.Comments[0].ReviewID
		if reviewID == "" || !reviewIDs[reviewID] {
			continue
		}
		nested[reviewID] = append(nested[reviewID], *e.Thread)
		nestedThread[e.ID] = true
	}
	if len(nested) == 0 {
		return entries
	}
	out := make([]PRTimelineEntry, 0, len(entries))
	for _, e := range entries {
		switch {
		case e.Kind == "thread" && nestedThread[e.ID]:
			continue
		case e.Kind == "single" && e.Item.Kind == "review" && len(nested[e.Item.ID]) > 0:
			out = append(out, PRTimelineEntry{ID: e.ID, Kind: "review", Item: e.Item, Threads: nested[e.Item.ID]})
		default:
			out = append(out, e)
		}
	}
	return out
}

// ChangeRequestCheck is one CI check in a change request snapshot.
type ChangeRequestCheck struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	URL   string `json:"url,omitempty"`
	State string `json:"state"` // "pending" | "failed" | "passed" | "neutral"
}

// ChangeRequestStatus is the persisted part of a watched change request: state, head commit and checks.
type ChangeRequestStatus struct {
	State          string               `json:"state"` // "open" | "closed" | "merged"
	HeadSha        string               `json:"headSha"`
	ChecksState    string               `json:"checksState"`
	Checks         []ChangeRequestCheck `json:"checks"`
	ReviewDecision string               `json:"reviewDecision,omitempty"`
	// Mergeable is false when the head conflicts with the base branch and nil while the forge has not computed it (GitHub UNKNOWN, GitLab checking).
	Mergeable *bool `json:"mergeable,omitempty"`
	// MergeStateStatus is the forge's merge readiness: GitHub's mergeStateStatus (CLEAN, BEHIND, BLOCKED, DIRTY, UNSTABLE, ...) or GitLab's detailed_merge_status (mergeable, need_rebase, conflict, ...).
	MergeStateStatus  string `json:"mergeStateStatus,omitempty"`
	UnresolvedThreads int    `json:"unresolvedThreads,omitempty"`
	Title             string `json:"title,omitempty"`
	// MergeCommit is the commit a merged change request ended in on its base branch.
	MergeCommit string `json:"mergeCommit,omitempty"`
}

// ChangeRequestActivity is a comment, inline comment, review or approval seen on a watched change request.
type ChangeRequestActivity struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // "comment" | "inline comment" | "review" | "approval"
	URL     string `json:"url"`
	Message string `json:"message,omitempty"`
}

// ChangeRequestSnapshot is one read of a watched change request.
type ChangeRequestSnapshot struct {
	ChangeRequestStatus
	Activity []ChangeRequestActivity `json:"activity"`
}

// ChangeRequestWatchRequest subscribes or unsubscribes a session from a change request URL.
type ChangeRequestWatchRequest struct {
	SessionID string `json:"sessionId"`
	URL       string `json:"url"`
}

// ChangeRequestSubscription is the result of subscribing: the current status plus whether the watch was registered (closed or merged change requests are not watched).
type ChangeRequestSubscription struct {
	URL        string `json:"url"`
	Subscribed bool   `json:"subscribed"`
	Stale      bool   `json:"stale"`
	ChangeRequestStatus
}

// ChangeRequestUnsubscription reports whether a watch or pending update was removed.
type ChangeRequestUnsubscription struct {
	URL     string `json:"url"`
	Removed bool   `json:"removed"`
}

// ChangeRequestWatch lists one session watching one change request.
type ChangeRequestWatch struct {
	URL         string    `json:"url"`
	Description string    `json:"description"`
	SessionID   string    `json:"sessionId"`
	StartedAt   time.Time `json:"startedAt"`
	State       string    `json:"state"`
	ChecksState string    `json:"checksState"`
}
