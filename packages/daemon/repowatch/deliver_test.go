//go:build !js

package repowatch

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var hooked = protocol.PullRequestEventsConfig{Webhook: protocol.GitHubHookConfig{Listen: "127.0.0.1:1", Secret: "0123456789abcdef"}}

// delivered is a running watcher that GitHub delivers to.
type delivered struct {
	*Watcher
	t    *testing.T
	gh   *githubtest.Server
	file string

	mu     sync.Mutex
	events []string
	last   Event
}

func newDelivered(t *testing.T, gh *githubtest.Server, file string) *delivered {
	t.Helper()
	d := &delivered{t: t, gh: gh, file: file}
	api := gh.APIURL()
	cl, err := github.NewClient(github.WithAuthToken(githubtest.Token), github.WithURLs(&api, nil))
	if err != nil {
		t.Fatal(err)
	}
	d.Watcher = New(Deps{
		File:    file,
		Client:  func(context.Context) (*github.Client, error) { return cl, nil },
		Refused: func() {},
		Owners:  func() []Owner { return nil },
		Emit: func(ev Event) {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.last = ev
			d.events = append(d.events, fmt.Sprintf("%s#%d", strings.TrimPrefix(ev.Type, "pr."), ev.PullRequest.Number))
		},
		Redact:   redactTest,
		Logf:     t.Logf,
		Interval: 20 * time.Millisecond,
		Settle:   10 * time.Millisecond,
	})
	t.Cleanup(d.Close)
	d.Start()
	d.Sync([]string{app}, hooked)
	d.Listening(true)
	d.rest()
	return d
}

// rest waits until the repository was read and no job is left.
func (d *delivered) rest() {
	d.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		d.Watcher.mu.Lock()
		r := d.repos[app]
		done := r != nil && r.caughtUp && len(d.jobs) == 0
		d.Watcher.mu.Unlock()
		if done && !d.poller.Observed(app) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	d.t.Fatal("the watch does not come to rest")
}

func (d *delivered) take() []string {
	d.rest()
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.events
	d.events = nil
	return out
}

func (d *delivered) want(what string, want ...string) {
	d.t.Helper()
	if got := d.take(); !slices.Equal(got, want) {
		d.t.Fatalf("%s: events %v, want %v", what, got, want)
	}
}

func (d *delivered) deliver(event, payload string) {
	d.t.Helper()
	if used, err := d.Deliver(event, []byte(payload)); err != nil || !used {
		d.t.Fatalf("%s: used %v, %v", event, used, err)
	}
}

// pull changes a pull request at GitHub, which delivers it.
func (d *delivered) pull(action string, p githubtest.Pull) {
	d.t.Helper()
	d.gh.SetPull(p)
	d.deliver("pull_request", string(githubtest.Delivery(action, p)))
}

func (d *delivered) push() {
	d.t.Helper()
	d.deliver("push", `{"ref":"refs/heads/main","repository":{"full_name":"acme/app"}}`)
}

func (d *delivered) requests() int { return d.gh.Answers(200) + d.gh.Answers(304) + d.gh.Merges() }

func TestDeliveriesBecomeEvents(t *testing.T) {
	gh := githubtest.New(t)
	d := newDelivered(t, gh, filepath.Join(t.TempDir(), "state.json"))
	d.want("an empty repository")

	d.pull("opened", pr(1, "open"))
	d.want("opened", "opened#1")
	if got := d.last.PullRequest; got.Title != "Change 1" || got.Branch != "feat/1" || got.HeadSHA != "sha1" {
		t.Errorf("pull request = %+v", got)
	}
	d.pull("opened", pr(1, "open"))
	d.want("the same delivery again")

	asked := pr(1, "open")
	asked.Reviewers = []string{"lisa"}
	d.pull("review_requested", asked)
	d.want("a requested review", "review_requested#1")

	before := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	d.pull("closed", pr(1, "merged"))
	d.want("merged", "merged#1")
	late := pr(1, "open")
	late.Created, late.Updated = before, before
	d.deliver("pull_request", string(githubtest.Delivery("synchronize", late)))
	d.want("an older delivery that arrives last")
}

// Nothing is asked of GitHub while nothing is delivered.
func TestNothingIsPolledWithAWebhook(t *testing.T) {
	gh := githubtest.New(t)
	gh.SetPull(pr(1, "open"))
	d := newDelivered(t, gh, filepath.Join(t.TempDir(), "state.json"))
	before := d.requests()
	for range 20 {
		d.Sync([]string{app}, hooked)
		d.Listening(true)
		time.Sleep(20 * time.Millisecond)
	}
	if got := d.requests() - before; got != 0 {
		t.Errorf("%d requests at rest, want none", got)
	}
}

func TestDeliveredChecks(t *testing.T) {
	gh := githubtest.New(t)
	d := newDelivered(t, gh, filepath.Join(t.TempDir(), "state.json"))
	now := time.Now().UTC().Add(time.Second)
	run := func(action string) {
		d.deliver("check_run", `{"action":"`+action+`","check_run":{"head_sha":"sha1"},"repository":{"full_name":"acme/app"}}`)
	}
	check := func(name, conclusion string) githubtest.Check {
		return githubtest.Check{Name: name, Conclusion: conclusion, At: now}
	}
	d.pull("opened", pr(1, "open"))
	d.want("opened", "opened#1")

	gh.SetChecks("sha1", check("lint", "success"), check("test", ""))
	run("completed")
	d.want("one of two passed")
	gh.SetChecks("sha1", check("lint", "success"), check("test", "failure"))
	run("completed")
	d.want("the other failed", "checks_failed#1")
	if got := d.last.PullRequest.FailedChecks; len(got) != 1 || got[0].Name != "test" {
		t.Errorf("failed checks = %+v", got)
	}
	gh.SetChecks("sha1", check("lint", "success"), check("test", "cancelled"))
	run("completed")
	d.want("a canceled rerun")
	gh.SetChecks("sha1", check("lint", "success"), check("test", "skipped"))
	run("completed")
	d.want("all passed", "checks_passed#1")
	d.deliver("check_suite", `{"action":"completed","check_suite":{"head_sha":"sha1"},"repository":{"full_name":"acme/app"}}`)
	d.want("the suite says so too")

	before := d.requests()
	d.deliver("status", `{"sha":"another","repository":{"full_name":"acme/app"}}`)
	d.rest()
	if got := d.requests() - before; got != 0 {
		t.Errorf("%d requests for a commit of no pull request", got)
	}

	// Checks of a push can end before the pull request is opened.
	gh.SetChecks("sha2", check("lint", "success"))
	d.pull("opened", pr(2, "open"))
	d.want("opened after its checks", "opened#2", "checks_passed#2")
}

func TestPushCausesConflicts(t *testing.T) {
	gh := githubtest.New(t)
	file := filepath.Join(t.TempDir(), "state.json")
	old := pr(1, "open")
	old.Conflict = true
	gh.SetPull(old)
	gh.SetPull(pr(2, "open"))
	gh.SetPull(pr(3, "open"))
	d := newDelivered(t, gh, file)
	d.want("a conflict from before the watch")

	set := func(n int, mergeable string) {
		p := pr(n, "open")
		p.Conflict, p.Unknown = mergeable == "CONFLICTING", mergeable == "UNKNOWN"
		gh.SetPull(p)
	}
	set(2, "UNKNOWN")
	d.push()
	time.Sleep(25 * time.Millisecond)
	set(2, "CONFLICTING")
	d.want("a conflict that GitHub has to work out first", "conflict#2")
	d.push()
	d.want("another push")

	set(2, "MERGEABLE")
	d.push()
	d.want("a resolved conflict", "conflict_resolved#2")
	set(2, "CONFLICTING")
	d.push()
	d.want("the next conflict", "conflict#2")

	// A restart keeps what was reported, and finds what happened meanwhile.
	d.Close()
	set(3, "CONFLICTING")
	gh.SetPull(pr(1, "merged"))
	d = newDelivered(t, gh, file)
	d.want("after a restart", "merged#1", "conflict#3")

	before := d.requests()
	d.deliver("push", `{"ref":"refs/heads/feat/2","repository":{"full_name":"acme/app"}}`)
	d.rest()
	if got := d.requests() - before; got != 0 {
		t.Errorf("%d requests for a push to a branch that nothing merges into", got)
	}
}

// A delivery that got lost does not hide behind a later one.
func TestCatchUpFindsLostDeliveries(t *testing.T) {
	gh := githubtest.New(t)
	d := newDelivered(t, gh, filepath.Join(t.TempDir(), "state.json"))
	hourAgo := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	d.Watcher.mu.Lock()
	d.repos[app].Since, d.repos[app].Cursor = hourAgo.Add(-time.Hour), hourAgo.Add(-time.Hour)
	d.Watcher.mu.Unlock()
	lost := pr(1, "merged")
	lost.Created, lost.Updated = hourAgo, hourAgo
	gh.SetPull(lost)
	for n := 2; n < pullPageSize+10; n++ {
		d.pull("opened", pr(n, "open"))
	}
	d.take()
	d.Listening(false)
	d.Listening(true)
	d.want("listening again", "opened#1", "merged#1")
}

func TestUselessDeliveries(t *testing.T) {
	gh := githubtest.New(t)
	d := newDelivered(t, gh, filepath.Join(t.TempDir(), "state.json"))
	off := false
	cfg := hooked
	cfg.Repos = []protocol.PullRequestEventsRepo{{Repo: "acme/off", Enabled: &off}}
	d.Sync([]string{app}, cfg)
	for name, c := range map[string]struct {
		event, payload string
		fails          bool
	}{
		"another event":      {event: "star", payload: `{}`},
		"a deleted branch":   {event: "push", payload: `{"ref":"refs/heads/main","deleted":true,"repository":{"full_name":"acme/app"}}`},
		"a tag":              {event: "push", payload: `{"ref":"refs/tags/v1","repository":{"full_name":"acme/app"}}`},
		"switched off":       {event: "status", payload: `{"sha":"x","repository":{"full_name":"Acme/Off"}}`},
		"no JSON":            {event: "push", payload: `payload=1`, fails: true},
		"no pull request":    {event: "pull_request", payload: `{"action":"opened","repository":{"full_name":"acme/app"}}`, fails: true},
		"no repository":      {event: "status", payload: `{"sha":"x"}`, fails: true},
		"a path as its name": {event: "status", payload: `{"sha":"x","repository":{"full_name":"acme/.."}}`, fails: true},
	} {
		if used, err := d.Deliver(c.event, []byte(c.payload)); used || (err != nil) != c.fails {
			t.Errorf("%s: used %v, %v", name, used, err)
		}
	}
	other := pr(7, "open")
	other.Repository = "acme/other"
	d.pull("opened", other)
	d.want("a repository without a session", "opened#7")

	d.Sync([]string{app}, protocol.PullRequestEventsConfig{})
	if used, err := d.Deliver("pull_request", githubtest.Delivery("opened", pr(8, "open"))); used || err != nil {
		t.Errorf("without a webhook: used %v, %v", used, err)
	}
}
