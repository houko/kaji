//go:build !js

package repowatch

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Between two full reads only the list is looked at. What it says is told of at once, and a merge has the conflicts looked up.
func TestGlancesBetweenFullReads(t *testing.T) {
	f := newFixture(t)
	f.SetInterval(0)
	f.gh.SetPull(pr(1, "open"))
	f.gh.SetPull(pr(2, "open"))
	f.want("the first read")
	f.want("the first list with an ETag")
	quiet := func() int {
		before := f.gh.Answers(200) + f.gh.Answers(304)
		f.want("nothing new")
		return f.gh.Answers(200) + f.gh.Answers(304) - before
	}
	if n := quiet(); n != 1 {
		t.Errorf("a glance took %d requests, want the list only", n)
	}
	paid := f.gh.Answers(200)
	quiet()
	if got := f.gh.Answers(200); got != paid {
		t.Errorf("a glance at a quiet repository cost %d requests", got-paid)
	}

	past := func(d time.Duration) {
		r := f.repos[app]
		r.fullAt, r.mergesAt = r.fullAt.Add(-d), r.mergesAt.Add(-d)
	}
	f.gh.SetChecks("sha2", githubtest.Check{Name: "test", Conclusion: "failure", At: time.Now().Add(time.Minute)})
	clash := pr(2, "open")
	clash.Conflict = true
	f.gh.SetPull(pr(1, "merged"))
	f.gh.SetPull(clash)
	past(hurryGap)
	f.want("a merge that causes a conflict", "merged#1", "conflict#2")
	f.want("the checks have their time")
	past(protocol.DefaultPullRequestEventsInterval)
	f.want("a full read", "checks_failed#2")
}

func TestListIsLookedAtEveryFewSeconds(t *testing.T) {
	f := newFixture(t)
	f.SetInterval(0)
	f.Sync([]string{app}, protocol.PullRequestEventsConfig{Interval: "5m"})
	if got := f.observed[app]; got != glanceEvery {
		t.Errorf("the list is read every %s", got)
	}
	f.Sync([]string{app}, hooked)
	if got := f.observed[app]; got != 0 {
		t.Errorf("with a webhook the list is read every %s", got)
	}
}
