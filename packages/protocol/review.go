package protocol

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Review session runs (Amp's code review): a separate reviewer session reads a session's changes against the repository's checks and leaves line-anchored review notes, which go back to the session that made the changes.
const (
	MsgReviewRunReq     = "review.run.request"
	MsgReviewRunResp    = "review.run.response"
	MsgReviewListReq    = "review.list.request"
	MsgReviewListResp   = "review.list.response"
	MsgReviewChecksReq  = "review.checks.request"
	MsgReviewChecksResp = "review.checks.response"
	MsgReviewSendReq    = "review.send.request"
	MsgReviewSendResp   = "review.send.response"
	MsgReviewAckReq     = "review.ack.request"
	MsgReviewAckResp    = "review.ack.response"
	// MsgReviewUpdatedEvent carries a ReviewRun whenever it changes.
	MsgReviewUpdatedEvent = "review.updated"
)

// ReviewSessionLabel marks a reviewer session (value "1"); it is a child of the session whose changes it reviews.
const ReviewSessionLabel = "kaji.review"

// IsReviewSession reports whether a is a reviewer session of a review run.
func IsReviewSession(a SessionSnapshot) bool { return a.Labels[ReviewSessionLabel] != "" }

// Caps on the checks a repository declares.
const (
	// ReviewCheckBodyMaxChars caps one check's criteria text.
	ReviewCheckBodyMaxChars = 8_000
	// ReviewChecksMax caps how many checks a workspace can have.
	ReviewChecksMax = 40
	// ReviewNoteBodyMaxChars caps the body of a note a reviewer writes.
	ReviewNoteBodyMaxChars = 4_000
	// ReviewDefaultCheck is the name of the built-in check every review applies unless the repository replaces it.
	ReviewDefaultCheck = "general"
)

// ReviewSeverity grades a check and the findings written for it.
type ReviewSeverity string

const (
	ReviewSeverityInfo    ReviewSeverity = "info"
	ReviewSeverityWarning ReviewSeverity = "warning"
	ReviewSeverityError   ReviewSeverity = "error"
)

// ParseReviewSeverity reads a severity; empty gives warning.
func ParseReviewSeverity(s string) (ReviewSeverity, error) {
	switch v := ReviewSeverity(strings.ToLower(strings.TrimSpace(s))); v {
	case "":
		return ReviewSeverityWarning, nil
	case ReviewSeverityInfo, ReviewSeverityWarning, ReviewSeverityError:
		return v, nil
	default:
		return "", fmt.Errorf("severity must be info, warning or error, got %q", s)
	}
}

// ReviewVerdict is a reviewer's conclusion.
type ReviewVerdict string

const (
	ReviewVerdictPass             ReviewVerdict = "pass"
	ReviewVerdictChangesRequested ReviewVerdict = "changes_requested"
)

// ReviewStatus is where a review run stands: running while its reviewer works, done once the reviewer finished with a verdict, stopped when it ended without one.
type ReviewStatus string

const (
	ReviewStatusRunning ReviewStatus = "running"
	ReviewStatusDone    ReviewStatus = "done"
	ReviewStatusStopped ReviewStatus = "stopped"
)

// ReviewScope is the changes a review reads: ReviewScopeWorkingTree (uncommitted changes), ReviewScopeBranch (everything since the merge base with the base branch, uncommitted changes included) or "turn:<id>" (what one turn of the reviewed session changed).
type ReviewScope string

const (
	ReviewScopeWorkingTree ReviewScope = "working_tree"
	ReviewScopeBranch      ReviewScope = "branch"
	reviewScopeTurnPrefix              = "turn:"
)

// ReviewTurnScope is the scope of one turn's changes.
func ReviewTurnScope(turnID string) ReviewScope { return ReviewScope(reviewScopeTurnPrefix + turnID) }

// TurnID returns the turn of a turn scope.
func (s ReviewScope) TurnID() (string, bool) {
	id, ok := strings.CutPrefix(string(s), reviewScopeTurnPrefix)
	return id, ok && id != ""
}

// Normalize gives the branch scope for an empty one and rejects an unknown one.
func (s ReviewScope) Normalize() (ReviewScope, error) {
	switch s {
	case "":
		return ReviewScopeBranch, nil
	case ReviewScopeWorkingTree, ReviewScopeBranch:
		return s, nil
	}
	if _, ok := s.TurnID(); ok {
		return s, nil
	}
	return "", fmt.Errorf("scope must be working_tree, branch or turn:<id>, got %q", string(s))
}

// ReviewCheck is one review criterion: Body is the text the reviewer applies to changed files matching Globs (all files when empty), and its findings default to Severity. Provider and Model, when set, pick the reviewer of a run whose only checks name them.
type ReviewCheck struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Severity    ReviewSeverity `json:"severity"`
	Globs       []string       `json:"globs,omitempty"`
	Provider    string         `json:"provider,omitempty"`
	Model       string         `json:"model,omitempty"`
	Body        string         `json:"body"`
	// Source is where the check comes from: "builtin", "kaji.yaml" or the path of its file relative to the checkout.
	Source string `json:"source,omitempty"`
}

var reviewCheckNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ValidateReviewCheckName reports whether name is a check handle: letters, digits, dots, dashes and underscores, starting with a letter or digit, at most 64 characters.
func ValidateReviewCheckName(name string) error {
	if !reviewCheckNameRe.MatchString(name) {
		return fmt.Errorf("invalid check name %q: use letters, digits, dots, dashes and underscores, starting with a letter or digit, at most 64 characters", name)
	}
	return nil
}

// ReviewProfile picks the reviewer session's provider, model and mode; empty fields fall back to the reviewed session's provider and model and the provider's read-only mode.
type ReviewProfile struct {
	Provider string `json:"provider,omitempty" yaml:"provider,omitempty"`
	Model    string `json:"model,omitempty" yaml:"model,omitempty"`
	Mode     string `json:"mode,omitempty" yaml:"mode,omitempty"`
}

// ReviewConfig is the daemon's review agent settings (DaemonConfig.Review); a repository's kaji.yaml `review` section overrides them per checkout.
type ReviewConfig struct {
	// AutoSend sends a finished review's findings to the reviewed session once it is idle, without waiting for the user.
	AutoSend bool          `json:"autoSend,omitempty" yaml:"auto_send,omitempty"`
	Profile  ReviewProfile `json:"profile" yaml:"profile,omitempty"`
}

// ReviewFindings counts a run's notes by severity.
type ReviewFindings struct {
	Total    int `json:"total"`
	Errors   int `json:"errors,omitempty"`
	Warnings int `json:"warnings,omitempty"`
	Infos    int `json:"infos,omitempty"`
}

// Add counts one finding of severity.
func (f *ReviewFindings) Add(s ReviewSeverity) {
	f.Total++
	switch s {
	case ReviewSeverityError:
		f.Errors++
	case ReviewSeverityInfo:
		f.Infos++
	default:
		f.Warnings++
	}
}

// ReviewRun is one review of SessionID's changes by the reviewer session ReviewerSessionID.
type ReviewRun struct {
	ID                string      `json:"id"`
	WorkspaceID       string      `json:"workspaceId"`
	SessionID         string      `json:"sessionId"`
	ReviewerSessionID string      `json:"reviewerSessionId"`
	Scope             ReviewScope `json:"scope"`
	// Checks names the checks the reviewer applies.
	Checks []string `json:"checks,omitempty"`
	Focus  string   `json:"focus,omitempty"`
	// Requests counts the review requests the run took: the first, then each one attached while it ran.
	Requests int            `json:"requests"`
	Status   ReviewStatus   `json:"status"`
	Verdict  ReviewVerdict  `json:"verdict,omitempty"`
	Summary  string         `json:"summary,omitempty"`
	Findings ReviewFindings `json:"findings"`
	// AutoSend sends the findings to the reviewed session once the run is done and that session is idle; SendPending marks a done run waiting for it.
	AutoSend    bool `json:"autoSend,omitempty"`
	SendPending bool `json:"sendPending,omitempty"`
	// SentAt is when the findings last went to the reviewed session.
	SentAt time.Time `json:"sentAt,omitzero"`
	// Acknowledged is set once the user dismissed the run's card; its reviewer is archived then.
	Acknowledged bool      `json:"acknowledged,omitempty"`
	CreatedAt    time.Time `json:"createdAt,omitzero"`
	UpdatedAt    time.Time `json:"updatedAt,omitzero"`
	FinishedAt   time.Time `json:"finishedAt,omitzero"`
}

// Finished reports whether the reviewer is no longer working on the run.
func (r ReviewRun) Finished() bool {
	return r.Status == ReviewStatusDone || r.Status == ReviewStatusStopped
}

// ReviewRunRequest asks for a review of SessionID's changes in Scope (branch when empty) against Checks (every applicable check when empty), with Focus as extra guidance. A request for a session whose review is still running is attached to that run instead of starting a second reviewer.
type ReviewRunRequest struct {
	WorkspaceID string      `json:"workspaceId,omitempty"`
	SessionID   string      `json:"sessionId"`
	Scope       ReviewScope `json:"scope,omitempty"`
	Checks      []string    `json:"checks,omitempty"`
	Focus       string      `json:"focus,omitempty"`
}

// ReviewRunResponse returns the run that took the request; Attached reports that it joined a running one.
type ReviewRunResponse struct {
	Run      ReviewRun `json:"run"`
	Attached bool      `json:"attached,omitempty"`
}

type ReviewListRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// ReviewListResponse lists a workspace's review runs, newest first.
type ReviewListResponse struct {
	Runs []ReviewRun `json:"runs"`
}

type ReviewChecksRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// ReviewChecksResponse lists the checks a workspace's reviews can apply, sorted by name; RepoError describes repository checks that could not be read and were left out.
type ReviewChecksResponse struct {
	Checks    []ReviewCheck `json:"checks"`
	RepoError string        `json:"repoError,omitempty"`
}

// ReviewRunTarget names a review run for the send and acknowledge requests.
type ReviewRunTarget struct {
	ReviewID string `json:"reviewId"`
}
