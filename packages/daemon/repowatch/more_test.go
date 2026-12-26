//go:build !js

package repowatch

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDraftBecomesReady(t *testing.T) {
	f := newFixture(t)
	draft := pr(1, "open")
	draft.Draft = true
	f.gh.SetPull(draft)
	f.want("a draft from before the watch")
	f.gh.SetPull(pr(1, "open"))
	f.want("ready", "ready_for_review#1")
	f.want("nothing new")
	f.gh.SetPull(draft)
	f.want("a draft again")
	f.gh.SetPull(pr(1, "merged"))
	f.want("merged as a draft", "merged#1")
}

func TestReviewsAndComments(t *testing.T) {
	f := newFixture(t)
	hourAgo := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	f.gh.SetPull(pr(1, "open"))
	f.gh.SetPull(pr(2, "open"))
	merged := pr(3, "merged")
	merged.Created, merged.Updated = hourAgo, hourAgo
	f.gh.SetPull(merged)
	say := func(n int, c githubtest.Comment) {
		c.Repository, c.Number, c.Author = app, n, "lisa"
		f.gh.AddComment(c)
		if c.Path == "" {
			f.gh.SetPull(pr(n, "open"))
		}
	}
	say(1, githubtest.Comment{Verdict: "APPROVED", At: hourAgo})
	say(1, githubtest.Comment{Path: "a.go", Text: "old", At: hourAgo})
	f.want("what was said before the watch")

	say(1, githubtest.Comment{Verdict: "CHANGES_REQUESTED", Text: "Please\n  rename it, not hunter2. " + strings.Repeat("x", maxCommentText)})
	say(1, githubtest.Comment{Path: "a.go", Text: "here"})
	say(2, githubtest.Comment{Verdict: "COMMENTED"}) // holds the next one
	say(2, githubtest.Comment{Path: "b.go", Text: "and here"})
	say(3, githubtest.Comment{Path: "c.go", Text: "too late"})
	f.want("a review of each", "review_comment#1", "review_comment#2")
	first := f.events[0].PullRequest.Comments
	if len(first) != 2 {
		t.Fatalf("comments = %+v", first)
	}
	if c := first[slices.IndexFunc(first, func(c protocol.HookReviewComment) bool { return c.Path == "" })]; c.Verdict != "changes_requested" || c.Author != "lisa" || !strings.HasPrefix(c.Text, "Please rename it, not [redacted]. xx") || len([]rune(c.Text)) != maxCommentText+1 || c.URL == "" {
		t.Errorf("review = %+v", c)
	}
	if c := f.events[1].PullRequest.Comments; len(c) != 1 || c[0].Path != "b.go" || c[0].Line != 7 || c[0].Text != "and here" || c[0].Verdict != "" {
		t.Errorf("comments = %+v", c)
	}
	f.want("nothing new")
	f.restart(protocol.PullRequestEventsConfig{})
	f.want("nothing new after a restart")
	say(2, githubtest.Comment{Verdict: "APPROVED"})
	f.want("an approval without words", "review_comment#2")
}

// A state file from before the comments were read must not make old ones news.
func TestUpgradeReportsNoOldComments(t *testing.T) {
	f := newFixture(t)
	f.gh.SetPull(pr(1, "open"))
	f.next()
	f.Watcher.mu.Lock()
	r := f.repos[app]
	r.Since, r.CommentsSince = time.Now().Add(-48*time.Hour), time.Time{}
	f.Watcher.mu.Unlock()
	for _, path := range []string{"", "a.go"} {
		f.gh.AddComment(githubtest.Comment{Repository: app, Number: 1, Author: "lisa", Verdict: "APPROVED", Path: path, At: time.Now().Add(-time.Hour).UTC()})
	}
	f.gh.SetPull(pr(1, "open"))
	f.want("comments of an hour ago")
}

func TestBehindIsReportedOnceUntilItCaughtUp(t *testing.T) {
	f := newFixture(t)
	old := pr(1, "open")
	old.Behind = 3
	f.gh.SetPull(old)
	f.gh.SetPull(pr(2, "open"))
	f.want("behind from before the watch")

	late := pr(2, "open")
	late.Behind = 2
	f.gh.SetPull(late)
	f.gh.SetBase("base1")
	f.want("the base branch moved", "behind#2")
	if ev := f.events[0].PullRequest; ev.BehindBy != 2 || ev.BaseBranch != "main" {
		t.Errorf("pull request = %+v", ev)
	}
	late.Behind = 5
	f.gh.SetPull(late)
	f.gh.SetBase("base2")
	f.want("still behind")
	f.restart(protocol.PullRequestEventsConfig{})
	f.want("still behind after a restart")
	if known := f.Pulls(); len(known) != 2 || !known[0].Behind || !known[1].Behind {
		t.Errorf("known = %+v", known)
	}

	fresh := pr(2, "open")
	fresh.SHA = "sha2b"
	f.gh.SetPull(fresh)
	f.want("caught up")
	fresh.Behind = 1
	f.gh.SetPull(fresh)
	f.gh.SetBase("base3")
	f.want("behind again", "behind#2")

	born := pr(3, "open")
	born.Behind = 1
	f.gh.SetPull(born)
	f.want("opened on an old commit", "opened#3", "behind#3")
}

// Many open pull requests take turns, and none is forgotten.
func TestBehindTakesTurns(t *testing.T) {
	f := newFixture(t)
	n := checksPerRead + 5
	for i := range n {
		f.gh.SetPull(pr(i+1, "open"))
	}
	f.next()
	f.next()
	for i := range n {
		p := pr(i+1, "open")
		p.Behind = 1
		f.gh.SetPull(p)
	}
	f.gh.SetBase("base1")
	if a, b, c := len(f.next()), len(f.next()), len(f.next()); a != checksPerRead || b != 5 || c != 0 {
		t.Errorf("%d, %d and %d events, want %d, 5 and none", a, b, c, checksPerRead)
	}
}

func TestDeliveredReviewsAndPushes(t *testing.T) {
	gh := githubtest.New(t)
	d := newDelivered(t, gh, filepath.Join(t.TempDir(), "state.json"))
	d.pull("opened", pr(1, "open"))
	d.want("opened", "opened#1")

	gh.AddComment(githubtest.Comment{Repository: app, Number: 1, Author: "lisa", Verdict: "APPROVED"})
	gh.AddComment(githubtest.Comment{Repository: app, Number: 1, Author: "lisa", Path: "a.go", Text: "nice"})
	d.deliver("pull_request_review", `{"action":"submitted","pull_request":{"number":1},"repository":{"full_name":"acme/app"}}`)
	d.deliver("pull_request_review_comment", `{"action":"created","pull_request":{"number":1},"repository":{"full_name":"acme/app"}}`)
	d.want("a review with a comment", "review_comment#1")
	if got := d.last.PullRequest.Comments; len(got) != 2 {
		t.Errorf("comments = %+v", got)
	}
	if used, err := d.Deliver("pull_request_review", []byte(`{"action":"dismissed","pull_request":{"number":1},"repository":{"full_name":"acme/app"}}`)); used || err != nil {
		t.Errorf("a dismissed review: used %v, %v", used, err)
	}

	late := pr(1, "open")
	late.Behind = 1
	gh.SetPull(late)
	gh.SetBase("base1")
	d.push()
	d.want("the base branch moved", "behind#1")
	d.push()
	d.want("the same push again")

	draft := pr(2, "open")
	draft.Draft = true
	d.pull("opened", draft)
	d.want("a draft", "opened#2")
	d.pull("ready_for_review", pr(2, "open"))
	d.want("ready", "ready_for_review#2")

	clash := pr(2, "open")
	clash.Conflict = true
	gh.SetPull(clash)
	d.push()
	d.want("a conflict", "conflict#2")
	gh.SetPull(pr(2, "open"))
	d.push()
	d.want("solved", "conflict_resolved#2")
}
