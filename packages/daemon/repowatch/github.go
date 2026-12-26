//go:build !js

package repowatch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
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

// checkSummary is what a commit's checks of one kind say together.
type checkSummary struct {
	Count   int  `json:"count,omitempty"`
	Running bool `json:"running,omitempty"`
	// Canceled says that one ended without a result, which is no failure and no success.
	Canceled bool `json:"canceled,omitempty"`
	// Last is when the last one ended.
	Last time.Time `json:"last,omitzero"`
}

// good reports whether no check stands in the way of a success, failures aside.
func (s checkSummary) good() bool { return !s.Running && !s.Canceled }

func (s *checkSummary) ended(at time.Time) {
	if at.After(s.Last) {
		s.Last = at
	}
}

type checks struct {
	checkSummary
	failed []failedCheck
}

// checkRuns reads the check runs of a commit, which GitHub Actions and most other services report. It returns no ETag for a commit with more than one page.
func (w *Watcher) checkRuns(ctx context.Context, cl *github.Client, repo, sha, etag string) (out checks, newTag string, unchanged bool, err error) {
	seen := 0
	for page := 1; page <= maxPages; page++ {
		var list github.ListCheckRunsResults
		resp, same, err := w.get(ctx, cl, fmt.Sprintf("repos/%s/commits/%s/check-runs?filter=latest&per_page=100&page=%d", repo, url.PathEscape(sha), page), etag, &list)
		if err != nil || same {
			return checks{}, etag, same, err
		}
		seen += len(list.CheckRuns)
		for _, c := range list.CheckRuns {
			out.Count++
			if c.GetStatus() != "completed" {
				out.Running = true
				continue
			}
			out.ended(c.GetCompletedAt().Time)
			switch c.GetConclusion() {
			case "failure", "timed_out", "action_required", "startup_failure":
				out.failed = append(out.failed, failedCheck{protocol.HookCheck{Name: c.GetName(), URL: webURL(c.GetHTMLURL())}, c.GetCompletedAt().Time})
			case "success", "neutral", "skipped":
			default:
				// A canceled run is not a failure: a newer push cancels the runs of the one before.
				out.Canceled = true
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
	return out, newTag, false, nil
}

// statuses reads the commit statuses, which older services report instead of check runs.
func (w *Watcher) statuses(ctx context.Context, cl *github.Client, repo, sha, etag string) (out checks, newTag string, unchanged bool, err error) {
	var st github.CombinedStatus
	resp, same, err := w.get(ctx, cl, fmt.Sprintf("repos/%s/commits/%s/status?per_page=100", repo, url.PathEscape(sha)), etag, &st)
	if err != nil || same {
		return checks{}, etag, same, err
	}
	for _, s := range st.Statuses {
		out.Count++
		switch s.GetState() {
		case "pending":
			out.Running = true
			continue
		case "failure", "error":
			out.failed = append(out.failed, failedCheck{protocol.HookCheck{Name: s.GetContext(), URL: webURL(s.GetTargetURL())}, s.GetUpdatedAt().Time})
		}
		out.ended(s.GetUpdatedAt().Time)
	}
	return out, resp.Header.Get("ETag"), false, nil
}

const mergeStatesQuery = `query($owner: String!, $name: String!, $base: String, $after: String) {
  repository(owner: $owner, name: $name) {
    pullRequests(states: OPEN, baseRefName: $base, first: 100, after: $after, orderBy: {field: UPDATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes { number headRefOid mergeable }
    }
  }
}`

// mergeState is whether GitHub can merge an open pull request: MERGEABLE, CONFLICTING, or UNKNOWN while it works that out, which it only does when asked.
type mergeState struct {
	Number     int    `json:"number"`
	HeadRefOid string `json:"headRefOid"`
	Mergeable  string `json:"mergeable"`
}

// mergeStates asks for all open pull requests into the branch base at once, or into any branch when it is empty. REST has no such list.
func (w *Watcher) mergeStates(ctx context.Context, cl *github.Client, repo, base string) ([]mergeState, error) {
	owner, name, _ := strings.Cut(repo, "/")
	vars := map[string]any{"owner": owner, "name": name}
	if base != "" {
		vars["base"] = base
	}
	var out []mergeState
	for range maxPages {
		req, err := cl.NewRequest(ctx, http.MethodPost, "graphql", map[string]any{"query": mergeStatesQuery, "variables": vars})
		if err != nil {
			return nil, err
		}
		var answer struct {
			Data struct {
				Repository struct {
					PullRequests struct {
						PageInfo struct {
							HasNextPage bool   `json:"hasNextPage"`
							EndCursor   string `json:"endCursor"`
						} `json:"pageInfo"`
						Nodes []mergeState `json:"nodes"`
					} `json:"pullRequests"`
				} `json:"repository"`
			} `json:"data"`
			Errors []struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"errors"`
		}
		resp, err := cl.Do(req, &answer)
		if err != nil {
			return nil, w.explain(err)
		}
		if len(answer.Errors) > 0 {
			if e := answer.Errors[0]; e.Type != "RATE_LIMITED" {
				return nil, fmt.Errorf("GitHub: %s", e.Message)
			}
			return nil, &git.RateLimitError{Host: gitHubHost, ResetAt: resp.Rate.Reset.Time}
		}
		list := answer.Data.Repository.PullRequests
		out = append(out, list.Nodes...)
		if !list.PageInfo.HasNextPage {
			break
		}
		vars["after"] = list.PageInfo.EndCursor
	}
	return out, nil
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
