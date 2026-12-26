//go:build !js

package repowatch

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const app = "acme/app"

type fixture struct {
	*Watcher
	t      *testing.T
	gh     *githubtest.Server
	owners []Owner
	events []Event
	file   string
}

// newFixture has a watcher of acme/app that is read by hand.
func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, gh: githubtest.New(t), file: filepath.Join(t.TempDir(), "state.json")}
	f.restart(protocol.PullRequestEventsConfig{})
	return f
}

func (f *fixture) restart(cfg protocol.PullRequestEventsConfig) {
	f.t.Helper()
	if f.Watcher != nil {
		f.Close()
	}
	api := f.gh.APIURL()
	cl, err := github.NewClient(github.WithAuthToken(githubtest.Token), github.WithURLs(&api, nil))
	if err != nil {
		f.t.Fatal(err)
	}
	f.Watcher = New(Deps{
		File:    f.file,
		Client:  func(context.Context) (*github.Client, error) { return cl, nil },
		Refused: func() {},
		Owners:  func() []Owner { return f.owners },
		Emit:    func(ev Event) { f.events = append(f.events, ev) },
		Redact:  redactTest,
		// Every read by hand reads everything.
		Interval: time.Nanosecond,
		Logf:     f.t.Logf,
	})
	f.Sync([]string{app}, cfg)
}

// next reads the repository once and returns the new events as "type#number".
func (f *fixture) next() []string {
	f.t.Helper()
	f.events = nil
	if err := f.read(f.t.Context(), app); err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, ev := range f.events {
		out = append(out, fmt.Sprintf("%s#%d", strings.TrimPrefix(ev.Type, "pr."), ev.PullRequest.Number))
	}
	return out
}

func (f *fixture) want(what string, want ...string) {
	f.t.Helper()
	if got := f.next(); !slices.Equal(got, want) {
		f.t.Fatalf("%s: events %v, want %v", what, got, want)
	}
}

func redactTest(text string) string { return strings.ReplaceAll(text, "hunter2", "[redacted]") }

func pr(n int, state string) githubtest.Pull {
	return githubtest.Pull{Repository: app, Number: n, Title: fmt.Sprintf("Change %d", n), Head: fmt.Sprintf("feat/%d", n), SHA: fmt.Sprintf("sha%d", n), State: state}
}

func TestEventsOfPullRequests(t *testing.T) {
	f := newFixture(t)
	hourAgo := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	old := pr(1, "open")
	old.Created, old.Updated = hourAgo, hourAgo
	merged := pr(2, "merged")
	merged.Created, merged.Updated = hourAgo, hourAgo
	f.gh.SetPull(old)
	f.gh.SetPull(merged)
	f.gh.SetChecks("sha1", githubtest.Check{Name: "test", Conclusion: "failure", At: hourAgo})
	f.want("what was there before the watch")

	f.gh.SetPull(pr(3, "open"))
	f.want("a new pull request", "opened#3")
	if got := f.events[0].PullRequest; got.Title != "Change 3" || got.URL != "https://github.com/acme/app/pull/3" || got.ProjectPath != app || got.Branch != "feat/3" || got.BaseBranch != "main" || got.State != "open" || got.HeadRepository != "" {
		t.Errorf("pull request = %+v", got)
	}
	f.want("nothing new")

	asked := pr(3, "open")
	asked.Reviewers = []string{"lisa"}
	f.gh.SetPull(asked)
	f.want("a requested review", "review_requested#3")
	if got := f.events[0].PullRequest.Reviewers; !slices.Equal(got, []string{"lisa"}) {
		t.Errorf("reviewers = %v", got)
	}
	asked.Title = "A better title"
	f.gh.SetPull(asked)
	f.want("an edit")

	f.gh.SetPull(pr(3, "merged"))
	f.gh.SetPull(pr(1, "closed"))
	if got := f.next(); len(got) != 2 || !slices.Contains(got, "merged#3") || !slices.Contains(got, "closed#1") {
		t.Fatalf("events = %v, want a merge and a close", got)
	}
	f.want("nothing new after the merge")

	f.gh.SetPull(pr(1, "open"))
	f.want("opened again", "opened#1")
	// Both steps between two reads are told of.
	f.gh.SetPull(pr(4, "merged"))
	f.want("opened and merged at once", "opened#4", "merged#4")
	commented := merged
	commented.Closed, commented.Updated = hourAgo, time.Now().UTC().Truncate(time.Second)
	f.gh.SetPull(commented)
	f.want("a comment on a pull request merged before the watch")
}

func TestFailedChecksAreReportedOnce(t *testing.T) {
	f := newFixture(t)
	f.next()
	f.gh.SetPull(pr(1, "open"))
	now := time.Now().UTC().Add(time.Second)
	f.gh.SetChecks("sha1", githubtest.Check{Name: "lint"}, githubtest.Check{Name: "old", Conclusion: "cancelled", At: now})
	f.want("running checks", "opened#1")

	lint := githubtest.Check{Name: "lint", Conclusion: "failure", At: now}
	f.gh.SetChecks("sha1", lint, githubtest.Check{Name: "test"})
	f.want("the first failure", "checks_failed#1")
	if got := f.events[0].PullRequest.FailedChecks; len(got) != 1 || got[0].Name != "lint" || got[0].URL == "" {
		t.Errorf("failed checks = %+v", got)
	}
	f.gh.SetChecks("sha1", lint, githubtest.Check{Name: "test", Conclusion: "failure", At: now})
	f.want("another failure of the same commit")

	f.gh.SetChecks("sha1", githubtest.Check{Name: "lint"})
	f.want("a rerun")
	f.gh.SetChecks("sha1", lint)
	f.want("a rerun that fails", "checks_failed#1")

	pushed := pr(1, "open")
	pushed.SHA = "sha1b"
	f.gh.SetPull(pushed)
	f.gh.SetChecks("sha1b", githubtest.Check{Name: "ci/legacy", Conclusion: "error", At: now, Status: true})
	f.want("a failed status of a new commit", "checks_failed#1")
	if got := f.events[0].PullRequest; got.HeadSHA != "sha1b" || len(got.FailedChecks) != 1 || got.FailedChecks[0].URL != "" {
		t.Errorf("pull request = %+v, want the new commit and no script as an address", got)
	}
}

// A restart neither repeats an event nor loses one that happened while the daemon was down.
func TestRestartGoesOn(t *testing.T) {
	f := newFixture(t)
	f.next()
	f.gh.SetPull(pr(1, "open"))
	f.want("a new pull request", "opened#1")
	f.restart(protocol.PullRequestEventsConfig{})
	f.want("after a restart")
	if got := f.Recent(); len(got) != 1 {
		t.Errorf("recent = %+v, want the event from before the restart", got)
	}

	f.Close()
	f.gh.SetPull(pr(1, "merged"))
	f.restart(protocol.PullRequestEventsConfig{})
	f.want("a merge while the daemon was down", "merged#1")
	got := f.Recent()
	if len(got) != 2 || got[0].Type != protocol.HookPROpened || got[1].ID != f.events[0].ID {
		t.Fatalf("recent = %+v", got)
	}
	f.Forget(got[0].ID)
	if got := f.Recent(); len(got) != 1 || got[0].Type != protocol.HookPRMerged {
		t.Errorf("recent = %+v, want what came after the digest", got)
	}
	f.Forget(got[1].ID)
	f.restart(protocol.PullRequestEventsConfig{})
	if got := f.Recent(); len(got) != 0 {
		t.Errorf("recent = %+v after it was dropped", got)
	}

	// After too long an absence the watch starts over.
	f.repos[app].ReadAt = time.Now().Add(-staleAfter - time.Hour)
	f.gh.SetPull(pr(2, "open"))
	f.want("an old state")
}

func TestQuietRepositoryCostsNothing(t *testing.T) {
	f := newFixture(t)
	f.gh.SetPull(pr(1, "open"))
	f.gh.SetChecks("sha1", githubtest.Check{Name: "test", Conclusion: "success", At: time.Now()})
	f.next()
	f.next()
	paid := f.gh.Answers(200)
	for range 5 {
		f.next()
	}
	if got := f.gh.Answers(200); got != paid {
		t.Errorf("%d answers were counted against the limit, want none", got-paid)
	}
	if got := f.gh.Answers(304); got < 15 {
		t.Errorf("%d unchanged answers, want one for each list, its checks and its statuses", got)
	}
}

// More changes than fit on a page, as after a night's sleep, are all found.
func TestManyChangesAtOnce(t *testing.T) {
	f := newFixture(t)
	f.next()
	n := pullPageSize*2 + 5
	for i := range n {
		f.gh.SetPull(pr(i+1, "merged"))
	}
	if got := f.next(); len(got) != 2*n {
		t.Fatalf("%d events, want %d", len(got), 2*n)
	}
	f.want("nothing new")
}

func TestLimitsPauseTheWatch(t *testing.T) {
	f := newFixture(t)
	f.gh.SetPull(pr(1, "open"))
	f.next()
	checked := f.gh.Answers(200) + f.gh.Answers(304)
	f.gh.SetRemaining(900)
	f.next()
	f.next()
	// The first of the two learns from its list what is left.
	if got := f.gh.Answers(200) + f.gh.Answers(304) - checked; got != 2 {
		t.Errorf("%d requests with little left, want the two lists only", got)
	}

	var limited *git.RateLimitError
	f.gh.SetRemaining(100)
	if err := f.read(t.Context(), app); !errors.As(err, &limited) || time.Until(limited.ResetAt) < 50*time.Minute {
		t.Errorf("nearly nothing left: %v", err)
	}

	f = newFixture(t)
	reset := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	f.gh.Limit(reset)
	if err := f.read(t.Context(), app); !errors.As(err, &limited) || !limited.ResetAt.Equal(reset) {
		t.Errorf("over the limit: %v, want a pause until %s", err, reset)
	}
	if got := f.Repositories(); len(got) != 1 || !strings.Contains(got[0].Error, "rate-limited") || got[0].ReadAt != nil {
		t.Errorf("repositories = %+v", got)
	}
}

func TestSettingsOfARepository(t *testing.T) {
	f := newFixture(t)
	f.next()
	f.Sync([]string{app}, protocol.PullRequestEventsConfig{Repos: []protocol.PullRequestEventsRepo{{Repo: "Acme/App", Events: []string{protocol.HookPRMerged}}, {Repo: "acme/listed"}}})
	f.gh.SetPull(pr(1, "open"))
	f.want("an event nobody wants")
	f.gh.SetPull(pr(1, "merged"))
	f.want("the one that is wanted", "merged#1")
	if got := f.Repositories(); len(got) != 2 || got[1].Repository != "acme/listed" {
		t.Errorf("repositories = %+v, want the listed one too", got)
	}

	// The last session is gone, and the repository is still watched for a while.
	f.Sync(nil, protocol.PullRequestEventsConfig{})
	if got := f.Repositories(); len(got) != 2 {
		t.Errorf("repositories = %+v without a session", got)
	}
	f.repos[app].UsedAt = time.Now().Add(-linger - time.Minute)
	f.Sync(nil, protocol.PullRequestEventsConfig{})
	if got := f.Repositories(); len(got) != 1 {
		t.Errorf("repositories = %+v long after the last session", got)
	}
	off := false
	f.Sync([]string{app}, protocol.PullRequestEventsConfig{Enabled: &off})
	if got := f.Repositories(); len(got) != 0 {
		t.Errorf("repositories = %+v while switched off", got)
	}
}

// The merge of a pull request can archive its session before the merge is seen.
func TestOwnerOutlivesItsSession(t *testing.T) {
	f := newFixture(t)
	f.owners = []Owner{{ServerID: "s1", Session: protocol.HookSession{ID: "se-1", Repository: "Acme/app", Branch: "feat/1"}}}
	f.next()
	f.gh.SetPull(pr(1, "open"))
	f.want("opened", "opened#1")
	if got := f.events[0].Owner; got == nil || got.Session.ID != "se-1" || got.ServerID != "s1" {
		t.Fatalf("owner = %+v", got)
	}
	f.owners = nil
	f.gh.SetPull(pr(1, "merged"))
	f.want("merged", "merged#1")
	if got := f.events[0].Owner; got == nil || got.Session.ID != "se-1" {
		t.Errorf("owner = %+v after the session was archived", got)
	}
}

// A session's link to its pull request can tell of the merge before the read of the repository does, or after it. It is sent once, with what is known.
func TestMergeIsReportedOnceFromBothSides(t *testing.T) {
	f := newFixture(t)
	f.gh.SetPull(pr(1, "open"))
	f.gh.SetPull(pr(2, "open"))
	f.next()
	link := func(n int) protocol.ChangeRequestRef {
		ref, ok := protocol.ParseChangeRequestURL(fmt.Sprintf("https://github.com/acme/app/pull/%d", n))
		if !ok {
			t.Fatal("no pull request")
		}
		return ref
	}
	owner := Owner{ServerID: "s1", Session: protocol.HookSession{ID: "se-1"}}
	f.events = nil
	f.Merged(link(1), owner)
	f.Merged(link(1), owner)
	if len(f.events) != 1 || f.events[0].Type != protocol.HookPRMerged || f.events[0].PullRequest.Title != "Change 1" || f.events[0].PullRequest.State != "merged" || f.events[0].Owner.Session.ID != "se-1" {
		t.Fatalf("events = %+v", f.events)
	}
	commented := pr(1, "open")
	commented.Title = "still open for this server of GitHub"
	f.gh.SetPull(commented)
	f.want("an answer that lags behind")
	f.gh.SetPull(pr(1, "merged"))
	f.want("the repository says so too")
	f.gh.SetPull(pr(2, "merged"))
	f.want("the repository says it first", "merged#2")
	f.events = nil
	f.Merged(link(2), owner)
	if len(f.events) != 0 {
		t.Errorf("events = %+v, want none that was sent before", f.events)
	}

	// What is not watched has nothing but the link.
	gitlab, _ := protocol.ParseChangeRequestURL("https://gitlab.com/acme/app/-/merge_requests/2")
	f.Merged(gitlab, owner)
	if len(f.events) != 1 || f.events[0].PullRequest.URL != gitlab.URL {
		t.Errorf("events = %+v", f.events)
	}
	f.events = nil
	f.Sync([]string{app}, protocol.PullRequestEventsConfig{Repos: []protocol.PullRequestEventsRepo{{Repo: app, Events: []string{protocol.HookPROpened}}}})
	f.Merged(link(9), owner)
	if len(f.events) != 0 {
		t.Errorf("events = %+v, want none of a repository without them", f.events)
	}
}

func TestOwnerOf(t *testing.T) {
	pull := protocol.HookPullRequest{ChangeRequestRef: protocol.ChangeRequestRef{ProjectPath: app, Number: 1, URL: "https://github.com/acme/app/pull/1"}, Branch: "feat/x", BaseBranch: "main"}
	session := func(id, repo, branch string, prs ...string) Owner {
		return Owner{ServerID: "s", Session: protocol.HookSession{ID: id, Repository: repo, Branch: branch, PullRequests: prs}}
	}
	branch, opener := session("branch", app, "feat/x"), session("opener", app, "main", pull.URL)
	worker := branch
	worker.Session.ID, worker.Session.ParentSessionID = "a-worker", "branch"
	fork := pull
	fork.HeadRepository = "lisa/app"
	last := session("last", app, "other")
	for name, c := range map[string]struct {
		pull   protocol.HookPullRequest
		last   *Owner
		owners []Owner
		want   string
	}{
		"nobody":                       {pull: pull, owners: []Owner{session("x", app, "main"), session("y", "acme/other", "feat/x")}},
		"the branch":                   {pull: pull, owners: []Owner{branch}, want: "branch"},
		"the parent of a worker":       {pull: pull, owners: []Owner{worker, branch}, want: "branch"},
		"who opened it":                {pull: pull, owners: []Owner{branch, opener}, want: "opener"},
		"the same branch in a fork":    {pull: fork, owners: []Owner{branch}},
		"the fork's branch":            {pull: fork, owners: []Owner{session("fork", "lisa/app", "feat/x")}, want: "fork"},
		"a reviewer takes the branch":  {pull: pull, last: &last, owners: []Owner{branch}, want: "last"},
		"who opened it is found later": {pull: pull, last: &last, owners: []Owner{last, opener}, want: "opener"},
	} {
		got := ""
		if o := ownerOf(c.pull, c.last, c.owners); o != nil {
			got = o.Session.ID
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
