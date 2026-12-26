//go:build !js

package repowatch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	gitHubHost = "github.com"
	// pullPageSize holds what changes between two reads; a longer absence reads more pages.
	pullPageSize = 30
	// openPageSize is for the first read, which takes over every open pull request.
	openPageSize = 100
	maxPages     = 10
	// abusePause is how long to wait after a secondary limit that names no time.
	abusePause = time.Minute
)

// get makes one request, conditional when etag is set; an unchanged answer does not count against GitHub's rate limit.
func (w *Watcher) get(ctx context.Context, cl *github.Client, path, etag string, out any) (resp *github.Response, unchanged bool, err error) {
	req, err := cl.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, false, err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err = cl.Do(req, out)
	if resp != nil && resp.Response != nil {
		if resp.Rate.Limit > 0 {
			w.mu.Lock()
			w.rate = resp.Rate
			w.mu.Unlock()
		}
		if resp.StatusCode == http.StatusNotModified {
			return resp, true, nil
		}
	}
	return resp, false, w.explain(err)
}

// explain turns GitHub's limits into the error that pauses the poller, and the common refusals into words for the user.
func (w *Watcher) explain(err error) error {
	if err == nil {
		return nil
	}
	if e, ok := errors.AsType[*github.RateLimitError](err); ok {
		return &git.RateLimitError{Host: gitHubHost, ResetAt: e.Rate.Reset.Time}
	}
	if e, ok := errors.AsType[*github.AbuseRateLimitError](err); ok {
		pause := abusePause
		if e.RetryAfter != nil {
			pause = *e.RetryAfter
		}
		return &git.RateLimitError{Host: gitHubHost, ResetAt: time.Now().Add(pause)}
	}
	if e, ok := errors.AsType[*github.ErrorResponse](err); ok && e.Response != nil {
		switch e.Response.StatusCode {
		case http.StatusUnauthorized:
			w.deps.Refused()
			return errors.New("GitHub refused the sign-in: sign in again with gh auth login or kaji project github login")
		case http.StatusNotFound:
			return errors.New("GitHub has no such repository, or the account of this computer may not read it")
		}
	}
	return err
}

// low reports whether less than one part in parts of the hour's requests is left. The user's other tools share them.
func (w *Watcher) low(parts int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.rate.Limit > 0 && w.rate.Remaining*parts < w.rate.Limit && time.Now().Before(w.rate.Reset.Time)
}

// pullList is the answer to a list of pull requests, the last updated ones first.
type pullList struct {
	pulls     []*github.PullRequest
	etag      string
	date      time.Time
	unchanged bool
}

// listPulls reads the pull requests that were updated at cursor or later.
func (w *Watcher) listPulls(ctx context.Context, cl *github.Client, repo, state string, size int, etag string, cursor time.Time) (pullList, error) {
	var out pullList
	for page := 1; page <= maxPages; page++ {
		if page > 1 {
			etag = ""
		}
		var list []*github.PullRequest
		resp, unchanged, err := w.get(ctx, cl, fmt.Sprintf("repos/%s/pulls?state=%s&sort=updated&direction=desc&per_page=%d&page=%d", repo, state, size, page), etag, &list)
		if err != nil {
			return out, err
		}
		if page == 1 {
			out.etag, out.unchanged = resp.Header.Get("ETag"), unchanged
			out.date = time.Now()
			// What is new is told by GitHub's clock.
			if d, err := http.ParseTime(resp.Header.Get("Date")); err == nil {
				out.date = d
			}
		}
		out.pulls = append(out.pulls, list...)
		if len(list) < size || list[len(list)-1].GetUpdatedAt().Before(cursor) {
			break
		}
	}
	return out, nil
}

func describe(repo string, pr *github.PullRequest) protocol.HookPullRequest {
	ref, ok := protocol.ParseChangeRequestURL(pr.GetHTMLURL())
	if !ok {
		ref = protocol.ChangeRequestRef{URL: pr.GetHTMLURL(), Forge: "github", Host: gitHubHost, ProjectPath: strings.ToLower(repo), Number: pr.GetNumber()}
	}
	out := protocol.HookPullRequest{
		ChangeRequestRef: ref,
		Title:            pr.GetTitle(),
		State:            stateOpen,
		Draft:            pr.GetDraft(),
		Author:           pr.GetUser().GetLogin(),
		Branch:           pr.GetHead().GetRef(),
		BaseBranch:       pr.GetBase().GetRef(),
		HeadSHA:          pr.GetHead().GetSHA(),
	}
	if head := pr.GetHead().GetRepo().GetFullName(); !strings.EqualFold(head, ref.ProjectPath) {
		out.HeadRepository = head
	}
	switch {
	case pr.MergedAt != nil:
		out.State = stateMerged
	case pr.GetState() == "closed":
		out.State = stateClosed
	}
	return out
}

func reviewers(repo string, pr *github.PullRequest) []string {
	var out []string
	for _, u := range pr.RequestedReviewers {
		out = append(out, u.GetLogin())
	}
	owner, _, _ := strings.Cut(repo, "/")
	for _, t := range pr.RequestedTeams {
		out = append(out, owner+"/"+t.GetSlug())
	}
	return out
}

// failedCheck is a check that failed at At.
type failedCheck struct {
	protocol.HookCheck
	At time.Time `json:"at"`
}

// checkRuns reads the check runs of a commit, which GitHub Actions and most other services report. It returns no ETag for a commit with more than one page.
func (w *Watcher) checkRuns(ctx context.Context, cl *github.Client, repo, sha, etag string) (failed []failedCheck, pending bool, newTag string, unchanged bool, err error) {
	seen := 0
	for page := 1; page <= maxPages; page++ {
		var list github.ListCheckRunsResults
		resp, same, err := w.get(ctx, cl, fmt.Sprintf("repos/%s/commits/%s/check-runs?filter=latest&per_page=100&page=%d", repo, url.PathEscape(sha), page), etag, &list)
		if err != nil || same {
			return nil, false, etag, same, err
		}
		seen += len(list.CheckRuns)
		pending = pending || list.GetTotal() == 0
		for _, c := range list.CheckRuns {
			pending = pending || c.GetStatus() != "completed"
			// A canceled run is not a failure: a newer push cancels the runs of the one before.
			if slices.Contains([]string{"failure", "timed_out", "action_required", "startup_failure"}, c.GetConclusion()) {
				failed = append(failed, failedCheck{protocol.HookCheck{Name: c.GetName(), URL: webURL(c.GetHTMLURL())}, c.GetCompletedAt().Time})
			}
		}
		if seen >= list.GetTotal() || len(list.CheckRuns) == 0 {
			if page == 1 {
				newTag = resp.Header.Get("ETag")
			}
			break
		}
		etag = ""
	}
	return failed, pending, newTag, false, nil
}

// statuses reads the commit statuses, which older services report instead of check runs.
func (w *Watcher) statuses(ctx context.Context, cl *github.Client, repo, sha, etag string) (failed []failedCheck, newTag string, unchanged bool, err error) {
	var st github.CombinedStatus
	resp, same, err := w.get(ctx, cl, fmt.Sprintf("repos/%s/commits/%s/status?per_page=100", repo, url.PathEscape(sha)), etag, &st)
	if err != nil || same {
		return nil, etag, same, err
	}
	for _, s := range st.Statuses {
		if s.GetState() == "failure" || s.GetState() == "error" {
			failed = append(failed, failedCheck{protocol.HookCheck{Name: s.GetContext(), URL: webURL(s.GetTargetURL())}, s.GetUpdatedAt().Time})
		}
	}
	return failed, resp.Header.Get("ETag"), false, nil
}

// mergeable reads whether a pull request can be merged without conflicts; nil when GitHub does not know yet, or says the same as with etag.
func (w *Watcher) mergeable(ctx context.Context, cl *github.Client, repo string, number int, etag string) (*bool, string, error) {
	var pr github.PullRequest
	resp, same, err := w.get(ctx, cl, fmt.Sprintf("repos/%s/pulls/%d", repo, number), etag, &pr)
	if err != nil || same {
		return nil, etag, err
	}
	return pr.Mergeable, resp.Header.Get("ETag"), nil
}

// webURL drops the address of a check that a browser should not open, since whoever reports a status chooses it.
func webURL(raw string) string {
	if u, err := url.Parse(raw); err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return raw
}
