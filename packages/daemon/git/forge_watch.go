//go:build !js

package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReadChangeRequest reads a watched change request through the adapter of the forge its URL belongs to, as Paseo's forge registry dispatches watch reads per provider. forge overrides the brand parsed from the URL (a Forgejo host is only known after probing).
func (s *Service) ReadChangeRequest(ctx context.Context, forge, canonical string) (protocol.ChangeRequestSnapshot, error) {
	ref, ok := protocol.ParseChangeRequestURL(canonical)
	if !ok {
		return protocol.ChangeRequestSnapshot{}, fmt.Errorf("invalid change request URL %q", canonical)
	}
	if forge != "" {
		ref.Forge = forge
	}
	factory, ok := forgeFactories[ref.Forge]
	if !ok {
		return protocol.ChangeRequestSnapshot{}, fmt.Errorf("unsupported forge %q", ref.Forge)
	}
	return factory(s).WatchSnapshot(ctx, ref)
}

// WatchSnapshot reads a GitHub pull request through the rate-limit aware GraphQL snapshot read.
func (g githubForge) WatchSnapshot(ctx context.Context, ref protocol.ChangeRequestRef) (protocol.ChangeRequestSnapshot, error) {
	return g.svc.ReadGitHubChangeRequest(ctx, ref.URL)
}

// ClassifyForgeError turns a forge read failure into a typed reason (protocol.ForgeFailure*) the UI can explain, as Cindy's PrStatusFailureReason does.
func ClassifyForgeError(err error) string {
	if err == nil {
		return ""
	}
	var rl *RateLimitError
	if errors.As(err, &rl) {
		return protocol.ForgeFailureRateLimited
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "not found on path"):
		return protocol.ForgeFailureCLIMissing
	case strings.Contains(msg, "auth login"), strings.Contains(msg, "not logged"), strings.Contains(msg, "no login"), strings.Contains(msg, "authentication"), strings.Contains(msg, "http 401"), strings.Contains(msg, "401 unauthorized"), strings.Contains(msg, "bad credentials"):
		return protocol.ForgeFailureNotAuthenticated
	case strings.Contains(msg, "could not resolve to"), strings.Contains(msg, "not found"), strings.Contains(msg, "http 404"):
		return protocol.ForgeFailureNotFound
	}
	return protocol.ForgeFailureError
}

// githubMergeable maps gh's mergeable (MERGEABLE, CONFLICTING, UNKNOWN) onto the tri-state Mergeable.
func githubMergeable(v string) *bool {
	switch strings.ToUpper(v) {
	case "MERGEABLE":
		return new(true)
	case "CONFLICTING":
		return new(false)
	}
	return nil
}

// gitlabMergeState is detailed_merge_status (GitLab 15.6+) or, on older self-managed instances, the legacy merge_status.
func gitlabMergeState(mr gitlabMR) string {
	if mr.DetailedMergeStatus != nil {
		return *mr.DetailedMergeStatus
	}
	return mr.MergeStatus
}

// gitlabMergeable is false when the merge request has conflicts and nil while GitLab is still checking it.
func gitlabMergeable(mr gitlabMR) *bool {
	switch gitlabMergeState(mr) {
	case "unchecked", "checking", "preparing", "cannot_be_merged_recheck":
		return nil
	}
	return new(!mr.HasConflicts)
}

// giteaListMergeable reads tea's string "mergeable" column; an empty value means Gitea has not computed it.
func giteaListMergeable(v string) *bool {
	switch strings.ToLower(v) {
	case "true":
		return new(true)
	case "false":
		return new(false)
	}
	return nil
}

// ciCheckWatchState collapses a forge-neutral CI check onto the watch states "passed", "failed", "pending" and "neutral".
func ciCheckWatchState(c protocol.CICheck) string {
	switch c.Conclusion {
	case "success":
		return "passed"
	case "failure", "timed_out", "action_required", "startup_failure":
		return "failed"
	case "neutral", "skipped", "cancelled":
		return "neutral"
	}
	if c.Status == "completed" {
		return "neutral"
	}
	return "pending"
}

// rollupChecksState summarizes check states: any failure, else anything pending, else passed when something passed.
func rollupChecksState(checks []protocol.ChangeRequestCheck) string {
	state := "neutral"
	for _, c := range checks {
		switch c.State {
		case "failed":
			return "failed"
		case "pending":
			state = "pending"
		case "passed":
			if state == "neutral" {
				state = "passed"
			}
		}
	}
	return state
}

// --- GitLab ---

type gitlabNote struct {
	ID         int    `json:"id"`
	Type       string `json:"type"`
	System     bool   `json:"system"`
	Resolvable bool   `json:"resolvable"`
	Resolved   bool   `json:"resolved"`
}

type gitlabDiscussion struct {
	ID    string       `json:"id"`
	Notes []gitlabNote `json:"notes"`
}

// gitlabPipelineWatchState maps a pipeline status onto the watch states.
func gitlabPipelineWatchState(status string) string {
	switch {
	case status == "success":
		return "passed"
	case status == "failed":
		return "failed"
	case gitlabActivePipelineStatuses[status]:
		return "pending"
	}
	return "neutral"
}

// WatchSnapshot reads a merge request, its head pipeline and its discussions by project path, so it works without a checkout of the project. Non-system notes are the activity; a discussion with an unresolved resolvable note counts as an unresolved thread.
func (gitlabForge) WatchSnapshot(ctx context.Context, ref protocol.ChangeRequestRef) (protocol.ChangeRequestSnapshot, error) {
	base := []string{"api"}
	if ref.Host != "gitlab.com" {
		base = append(base, "--hostname", ref.Host)
	}
	endpoint := "projects/" + url.PathEscape(ref.ProjectPath) + "/merge_requests/" + strconv.Itoa(ref.Number)
	var mr gitlabMR
	if err := forgeCLIJSON(ctx, "", "glab", &mr, append(base, endpoint)...); err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	discussions, err := gitlabDiscussions[gitlabDiscussion](ctx, "", append(base, endpoint+"/discussions")...)
	if err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	return gitlabWatchSnapshot(mr, discussions), nil
}

func gitlabWatchSnapshot(mr gitlabMR, discussions []gitlabDiscussion) protocol.ChangeRequestSnapshot {
	state := mapGitLabMRState(mr.State)
	if mr.MergedAt != nil && *mr.MergedAt != "" {
		state = "merged"
	}
	mergeCommit := cmp.Or(mr.MergeCommitSHA, mr.SquashCommitSHA)
	if state == "merged" {
		// A fast-forward merge makes no commit of its own.
		mergeCommit = cmp.Or(mergeCommit, mr.SHA)
	}
	snap := protocol.ChangeRequestSnapshot{
		ChangeRequestStatus: protocol.ChangeRequestStatus{
			State:            state,
			HeadSha:          mr.SHA,
			ChecksState:      "neutral",
			Checks:           []protocol.ChangeRequestCheck{},
			Mergeable:        gitlabMergeable(mr),
			MergeStateStatus: gitlabMergeState(mr),
			Title:            mr.Title,
			MergeCommit:      mergeCommit,
		},
		Activity: []protocol.ChangeRequestActivity{},
	}
	if p := mr.HeadPipeline; p != nil && p.ID != 0 {
		st := gitlabPipelineWatchState(p.Status)
		snap.Checks = append(snap.Checks, protocol.ChangeRequestCheck{ID: "pipeline-" + strconv.Itoa(p.ID), Name: "pipeline", URL: httpURL(p.WebURL), State: st})
		snap.ChecksState = st
	}
	for _, d := range discussions {
		unresolved := false
		for _, n := range d.Notes {
			if n.System {
				continue
			}
			kind := "comment"
			if n.Type == "DiffNote" {
				kind = "inline comment"
			}
			snap.Activity = append(snap.Activity, protocol.ChangeRequestActivity{ID: "note-" + strconv.Itoa(n.ID), Kind: kind, URL: mr.WebURL + "#note_" + strconv.Itoa(n.ID)})
			unresolved = unresolved || (n.Resolvable && !n.Resolved)
		}
		if unresolved {
			snap.UnresolvedThreads++
		}
	}
	return snap
}

// --- Gitea family ---

type giteaComment struct {
	ID      int    `json:"id"`
	HTMLURL string `json:"html_url"`
}

type giteaReview struct {
	ID      int    `json:"id"`
	State   string `json:"state"`
	HTMLURL string `json:"html_url"`
}

// WatchSnapshot reads a pull request, its head commit status, comments and reviews through the tea login for the URL's host.
func (g giteaForge) WatchSnapshot(ctx context.Context, ref protocol.ChangeRequestRef) (protocol.ChangeRequestSnapshot, error) {
	logins, err := forgeCLI(ctx, "", "tea", "login", "list", "-o", "json")
	if err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	host, _, _ := strings.Cut(ref.Host, ":")
	login := teaLoginForHost(logins, host)
	if login == "" {
		return protocol.ChangeRequestSnapshot{}, fmt.Errorf("tea has no login for %s; run tea login add", ref.Host)
	}
	owner, name, _ := strings.Cut(ref.ProjectPath, "/")
	repo := "repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
	n := strconv.Itoa(ref.Number)
	api := func(out any, endpoint string) error {
		return forgeCLIJSON(ctx, "", "tea", out, "api", "--login", login, endpoint)
	}
	var p giteaPRAPI
	if err := api(&p, repo+"/pulls/"+n); err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	var combined giteaCombinedStatus
	if p.Head.SHA != "" {
		_ = api(&combined, repo+"/commits/"+url.PathEscape(p.Head.SHA)+"/status")
	}
	var comments []giteaComment
	if err := api(&comments, repo+"/issues/"+n+"/comments"); err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	var reviews []giteaReview
	if err := api(&reviews, repo+"/pulls/"+n+"/reviews"); err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	return giteaWatchSnapshot(p, combined, comments, reviews), nil
}

func giteaWatchSnapshot(p giteaPRAPI, combined giteaCombinedStatus, comments []giteaComment, reviews []giteaReview) protocol.ChangeRequestSnapshot {
	state := mapGiteaState(p.State)
	if p.Merged {
		state = "merged"
	}
	snap := protocol.ChangeRequestSnapshot{
		ChangeRequestStatus: protocol.ChangeRequestStatus{
			State:     state,
			HeadSha:   p.Head.SHA,
			Checks:    []protocol.ChangeRequestCheck{},
			Mergeable: p.Mergeable,

			Title:       p.Title,
			MergeCommit: p.MergeCommitSHA,
		},
		Activity: []protocol.ChangeRequestActivity{},
	}
	for _, s := range combined.Statuses {
		c := giteaCommitStatusCheck(s)
		snap.Checks = append(snap.Checks, protocol.ChangeRequestCheck{ID: "status-" + strconv.Itoa(s.ID), Name: c.Name, URL: httpURL(c.URL), State: ciCheckWatchState(c)})
	}
	snap.ChecksState = rollupChecksState(snap.Checks)
	for _, c := range comments {
		snap.Activity = append(snap.Activity, protocol.ChangeRequestActivity{ID: "comment-" + strconv.Itoa(c.ID), Kind: "comment", URL: c.HTMLURL})
	}
	for _, r := range reviews {
		kind := "review"
		switch strings.ToUpper(r.State) {
		case "PENDING":
			continue
		case "APPROVED":
			kind = "approval"
		}
		snap.Activity = append(snap.Activity, protocol.ChangeRequestActivity{ID: "review-" + strconv.Itoa(r.ID), Kind: kind, URL: r.HTMLURL})
	}
	return snap
}
