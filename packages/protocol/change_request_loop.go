package protocol

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Change request write-back and session PR follow-up messages: replying to and resolving review threads, submitting reviews, and the pull/merge requests linked to sessions from their output.
const (
	MsgForgePRThreadReplyReq    = "checkout.forge.pr.thread.reply.request"
	MsgForgePRThreadReplyResp   = "checkout.forge.pr.thread.reply.response"
	MsgForgePRThreadResolveReq  = "checkout.forge.pr.thread.resolve.request"
	MsgForgePRThreadResolveResp = "checkout.forge.pr.thread.resolve.response"
	MsgForgePRReviewSubmitReq   = "checkout.forge.pr.review.submit.request"
	MsgForgePRReviewSubmitResp  = "checkout.forge.pr.review.submit.response"
	MsgSessionPRRefListReq      = "session.pr_refs.list.request"
	MsgSessionPRRefListResp     = "session.pr_refs.list.response"
	MsgSessionPRRefsEvent       = "session.pr_refs.update"
)

// Review events accepted by ForgePRReviewRequest, named as GitHub's PullRequestReviewEvent.
const (
	PRReviewComment        = "COMMENT"
	PRReviewApprove        = "APPROVE"
	PRReviewRequestChanges = "REQUEST_CHANGES"
)

// ForgePRThreadReplyRequest answers a review thread of change request Number in cwd's repository.
type ForgePRThreadReplyRequest struct {
	Cwd      string `json:"cwd"`
	Number   int    `json:"number"`
	ThreadID string `json:"threadId"`
	Body     string `json:"body"`
}

// ForgePRThreadResolveRequest resolves or reopens a review thread.
type ForgePRThreadResolveRequest struct {
	Cwd      string `json:"cwd"`
	Number   int    `json:"number"`
	ThreadID string `json:"threadId"`
	Resolved bool   `json:"resolved"`
}

// ForgePRReviewComment is an inline comment submitted with a review, on the new side of the diff. Line and StartLine are 1-based; StartLine is set for a multi-line range.
type ForgePRReviewComment struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	StartLine int    `json:"startLine,omitempty"`
	Body      string `json:"body"`
}

// ForgePRReviewRequest submits a review (PRReviewComment, PRReviewApprove or PRReviewRequestChanges) with an optional summary and inline comments.
type ForgePRReviewRequest struct {
	Cwd      string                 `json:"cwd"`
	Number   int                    `json:"number"`
	Event    string                 `json:"event"`
	Body     string                 `json:"body,omitempty"`
	Comments []ForgePRReviewComment `json:"comments,omitempty"`
	// ExpectedHeadSHA is the head commit the reviewer read; when set, the review is refused if the head moved and is pinned to that commit.
	ExpectedHeadSHA string `json:"expectedHeadSha,omitempty"`
}

// ChangeRequestRef is a pull or merge request recognized by its web URL: a GitHub pull request (/pull/N), a GitLab merge request (/-/merge_requests/N) or a Gitea-family pull request (/pulls/N).
type ChangeRequestRef struct {
	// URL is the canonical form: https, lower-case host and project path, no query, fragment or sub-page.
	URL         string `json:"url"`
	Forge       string `json:"forge"`
	Host        string `json:"host"`
	ProjectPath string `json:"projectPath"`
	Number      int    `json:"number"`
}

// Label renders "owner/repo #N" ("group/project !N" on GitLab), prefixed by the host off the forge's cloud host.
func (r ChangeRequestRef) Label() string {
	project := r.ProjectPath
	if ForgeForCloudHost(r.Host) == "" {
		project = r.Host + "/" + project
	}
	return project + " " + LookupForgeDefinition(r.Forge).ChangeRequestPrefix + strconv.Itoa(r.Number)
}

var crURLStopByte = func() [128]bool {
	var t [128]bool
	for c := range 33 {
		t[c] = true
	}
	for _, c := range []byte("<>\"'`()[]{}|\\^") {
		t[c] = true
	}
	return t
}()

func parsePositiveInt32(s string) (int, bool) {
	if len(s) == 0 || len(s) > 10 || s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	if n > 2147483647 {
		return 0, false
	}
	return int(n), true
}

// hasChangeRequestPathHint reports whether s could contain a recognized PR/MR route before running url.Parse.
func hasChangeRequestPathHint(s string) bool {
	if strings.IndexByte(s, '%') >= 0 {
		return true
	}
	return strings.Contains(s, "/pull/") || strings.Contains(s, "/pulls/") || strings.Contains(s, "/-/merge_requests/")
}

// ParseChangeRequestURL recognizes a change request web URL. The route decides the forge family; a cloud host must belong to that family, and a Gitea-family URL on a cloud host keeps the brand (codeberg, gitea).
func ParseChangeRequestURL(input string) (ChangeRequestRef, bool) {
	trimmed := strings.TrimSpace(input)
	if len(trimmed) < 12 {
		return ChangeRequestRef{}, false
	}
	if !(strings.EqualFold(trimmed[:7], "http://") || strings.EqualFold(trimmed[:8], "https://")) {
		return ChangeRequestRef{}, false
	}
	if !hasChangeRequestPathHint(trimmed) {
		return ChangeRequestRef{}, false
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return ChangeRequestRef{}, false
	}
	host := NormalizeForgeHost(u.Hostname())
	if port := u.Port(); port != "" {
		host += ":" + port
	}
	p := strings.Trim(u.Path, "/")
	var segBuf [16]string
	segs := segBuf[:0]
	for {
		var seg string
		if idx := strings.IndexByte(p, '/'); idx >= 0 {
			seg, p = p[:idx], p[idx+1:]
		} else {
			seg, p = p, ""
		}
		if seg == "" || seg == "." || seg == ".." {
			return ChangeRequestRef{}, false
		}
		segs = append(segs, seg)
		if p == "" {
			break
		}
	}
	ref := ChangeRequestRef{Host: host}
	cloud := ForgeForCloudHost(u.Hostname())
	for i := 0; i+1 < len(segs); i++ {
		if segs[i] == "-" && segs[i+1] == "merge_requests" && i >= 2 && i+2 < len(segs) {
			if n, ok := parsePositiveInt32(segs[i+2]); ok {
				ref.Forge = "gitlab"
				ref.Number = n
				ref.ProjectPath = lowerASCIIFast(strings.Join(segs[:i], "/"))
				break
			}
		}
	}
	if ref.Forge == "" && len(segs) >= 4 {
		if n, ok := parsePositiveInt32(segs[3]); ok {
			switch segs[2] {
			case "pull":
				ref.Forge = "github"
				ref.Number = n
			case "pulls":
				ref.Forge = "gitea"
				if cloud == "codeberg" || cloud == "gitea" {
					ref.Forge = cloud
				}
				ref.Number = n
			}
			ref.ProjectPath = lowerASCIIFast(segs[0]) + "/" + lowerASCIIFast(segs[1])
		}
	}
	if ref.Forge == "" || (cloud != "" && changeRequestFamily(cloud) != changeRequestFamily(ref.Forge)) {
		return ChangeRequestRef{}, false
	}
	ref.URL = "https://" + host + "/" + ref.ProjectPath + strings.TrimSuffix(LookupForgeDefinition(ref.Forge).ChangeRequestPath, "/") + "/" + strconv.Itoa(ref.Number)
	return ref, true
}

// changeRequestFamily groups the Gitea brands, which share routes and the tea CLI.
func changeRequestFamily(forge string) string {
	switch forge {
	case "gitea", "forgejo", "codeberg":
		return "gitea"
	}
	return forge
}

// ExtractChangeRequestRefs finds change request URLs anywhere in text (session prose, command output, Markdown links), in order of first appearance and without duplicates.
func ExtractChangeRequestRefs(text string) []ChangeRequestRef {
	if !strings.Contains(text, "http") {
		return nil
	}
	var refs []ChangeRequestRef
	var seen map[string]bool
	for rest := text; ; {
		i := strings.Index(rest, "http")
		if i < 0 {
			break
		}
		rest = rest[i:]
		end := len(rest)
		for j := 0; j < len(rest); j++ {
			c := rest[j]
			if c < 128 && crURLStopByte[c] {
				end = j
				break
			}
		}
		candidate := strings.TrimRight(rest[:end], ".,;:!?*_~")
		if ref, ok := ParseChangeRequestURL(candidate); ok {
			if seen != nil {
				if !seen[ref.URL] {
					seen[ref.URL] = true
					refs = append(refs, ref)
				}
			} else {
				dup := false
				for j := range refs {
					if refs[j].URL == ref.URL {
						dup = true
						break
					}
				}
				if !dup {
					refs = append(refs, ref)
					if len(refs) == 16 {
						seen = make(map[string]bool, 32)
						for j := range refs {
							seen[refs[j].URL] = true
						}
					}
				}
			}
		}
		if end == 0 {
			end = 4
		}
		rest = rest[end:]
	}
	return refs
}

// Origins of a session's change request link.
const (
	SessionPRRefMentioned = "mentioned" // the URL appeared in the session's prose or tool output
	SessionPRRefCreated   = "created"   // the session's own create command (gh pr create, glab mr create, tea pr create) printed it
)

// Typed reasons a linked change request could not be read, so the badge can say how to fix access.
const (
	ForgeFailureCLIMissing       = "cli_missing"
	ForgeFailureNotAuthenticated = "not_authenticated"
	ForgeFailureNotFound         = "not_found"
	ForgeFailureRateLimited      = "rate_limited"
	ForgeFailureError            = "error"
)

// SessionPRRef is a change request linked to a session because its URL appeared in the session's output, with the last status the daemon read for it.
type SessionPRRef struct {
	SessionID   string    `json:"sessionId"`
	Origin      string    `json:"origin"` // SessionPRRefMentioned | SessionPRRefCreated
	FirstSeenAt time.Time `json:"firstSeenAt"`
	ChangeRequestRef
	Status    *ChangeRequestStatus `json:"status,omitempty"`
	CheckedAt *time.Time           `json:"checkedAt,omitempty"`
	// Failure is the typed reason the last read failed (ForgeFailure*); FailureDetail is the forge CLI's message.
	Failure       string `json:"failure,omitempty"`
	FailureDetail string `json:"failureDetail,omitempty"`
}

// NeedsAttention reports an open change request with failed checks, unresolved review threads or a merge conflict, as Cindy's shouldShowPrAttentionDot does.
func (r SessionPRRef) NeedsAttention() bool {
	st := r.Status
	return st != nil && st.State == "open" && (st.ChecksState == "failed" || st.UnresolvedThreads > 0 || st.HasConflict())
}

// SessionPRRefsUpdate is the payload of MsgSessionPRRefsEvent: the complete list of one session's linked change requests.
type SessionPRRefsUpdate struct {
	SessionID string         `json:"sessionId"`
	Refs      []SessionPRRef `json:"refs"`
}

// HasConflict reports a merge conflict with the base branch. A Mergeable the forge has not computed yet (nil) is not a conflict.
func (s ChangeRequestStatus) HasConflict() bool {
	return (s.Mergeable != nil && !*s.Mergeable) || s.MergeStateStatus == "DIRTY"
}

// BehindBase reports a head that must be updated from the base branch before merging: GitHub's BEHIND merge state or GitLab's need_rebase.
func (s ChangeRequestStatus) BehindBase() bool {
	return s.MergeStateStatus == "BEHIND" || s.MergeStateStatus == "need_rebase"
}
