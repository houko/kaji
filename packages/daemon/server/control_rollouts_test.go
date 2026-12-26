//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/rolloutlog"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// rolloutBench drives the tracker of a center by hand: its own daemon and the host "h", with versions the test sets and an order of commits that stands for GitHub.
type rolloutBench struct {
	*filterBench
	r   *controlRollouts
	now time.Time
	// commits lists the versions in the order of their commits, which is not that of their numbers.
	commits []string
	asked   int
}

func newRolloutBench(t *testing.T, commits ...string) *rolloutBench {
	t.Helper()
	b := &rolloutBench{filterBench: newFilterBench(t, ""), now: time.Now(), commits: commits}
	b.c.following.Wait()
	b.h.cli = nil
	// What the daemon noted about itself since it started is not of this test.
	b.r = b.c.rollouts
	b.r.state = rolloutState{Heard: map[string]time.Time{}, Versions: map[string]string{}, Failed: map[string]string{}, Commits: map[string]string{}}
	b.r.compare = func(_ context.Context, _, base, head string) (commitRange, error) {
		b.asked++
		i, j := slices.Index(b.commits, strings.TrimPrefix(base, "v")), slices.Index(b.commits, strings.TrimPrefix(head, "v"))
		if i < 0 || j < 0 {
			return commitRange{}, errors.New("404")
		}
		out := commitRange{behind: j < i}
		for n := j; n > i; n-- {
			out.commits++
			out.pulls = append(out.pulls, protocol.RolloutPullRequest{Number: n})
		}
		return out, nil
	}
	return b
}

func (b *rolloutBench) run(local, host string, after time.Duration) {
	b.c.mu.Lock()
	b.c.local.version, b.h.version = local, host
	b.c.mu.Unlock()
	b.now = b.now.Add(after)
	b.r.step(b.t.Context(), b.now)
}

func (b *rolloutBench) hear(eventType string, r protocol.HookRollout) {
	b.r.hear("srv-watch", protocol.HookEvent{ID: "x", Type: eventType, Time: b.now, Rollout: &r})
	b.now = b.now.Add(time.Millisecond)
}

func numbers(pulls []protocol.RolloutPullRequest) (out []int) {
	for _, p := range pulls {
		out = append(out, p.Number)
	}
	return out
}

func states(hosts []protocol.RolloutHost) (out []string) {
	for _, h := range hosts {
		out = append(out, h.State)
	}
	return out
}

func TestControlCenterSeesHostsThatUpdateThemselves(t *testing.T) {
	const v1, v2, v3 = "0.2.0.1", "0.2.0.2", "0.2.0.3"
	// The number of 0.2.0.9 is higher, but it was built from the oldest commit.
	b := newRolloutBench(t, "0.2.0.9", v1, v2, v3)
	b.run(v1, v1, 0)
	b.want("the first look")
	b.run(v1, v3, time.Minute)
	b.want("a version that may not stay")
	b.run(v1, v1, 30*time.Second)
	b.run(v1, v1, time.Hour)
	b.want("it did not stay")

	b.run(v1, v3, 0)
	b.run(v1, v3, time.Minute)
	ev := b.want("another version for a minute", protocol.HookRolloutHostRolled)[0]
	if r := ev.Rollout; ev.HostName != "alpha" || r.Version != v3 || r.Host.PreviousVersion != v1 || !slices.Equal(numbers(r.PullRequests), []int{3, 2}) || r.LiveEverywhere || !slices.Equal(states(r.Hosts), []string{"behind", "live"}) {
		t.Errorf("event = %+v", r)
	}
	b.run(v3, v3, 0)
	b.run(v3, v3, time.Minute)
	if r := b.want("the last host", protocol.HookRolloutHostRolled)[0].Rollout; !r.LiveEverywhere {
		t.Errorf("event = %+v", r)
	}

	// Back to a lower number is a rollback, on to a higher one that lacks commits is said.
	b.run(v3, v2, 0)
	b.run(v3, v2, time.Minute)
	if r := b.want("a host that went back", protocol.HookRolloutHostFailed)[0].Rollout; r.Version != v3 || !r.Host.RolledBack || r.Host.Version != v2 || !slices.Equal(numbers(r.PullRequests), []int{3}) {
		t.Errorf("event = %+v", r)
	}
	b.run(v3, "0.2.0.9", 0)
	b.run(v3, "0.2.0.9", time.Minute)
	if r := b.want("a higher number of an older commit", protocol.HookRolloutHostRolled)[0].Rollout; !slices.Equal(numbers(r.LostPullRequests), []int{2, 1}) || len(r.PullRequests) != 0 {
		t.Errorf("event = %+v", r)
	}

	// Nothing is said again, also by the next center.
	compare := b.r.compare
	b.r = newControlRollouts(b.c)
	b.r.compare = compare
	b.run(v3, "0.2.0.9", time.Hour)
	b.want("the same versions after a restart")
}

func TestControlCenterCompletesWhatARolloutTells(t *testing.T) {
	const v1, v2 = "0.2.0.1", "0.2.0.2"
	b := newRolloutBench(t, "c1", "c2", "c3")
	b.r.state.Commits[v1] = "c1"
	b.run(v1, v1, 0)
	r := protocol.HookRollout{Repository: "acme/app", Commit: "c2", Version: v2, PullRequests: []protocol.RolloutPullRequest{{Number: 7}}}
	b.hear(protocol.HookRolloutBuildStarted, protocol.HookRollout{Commit: "c2"})
	local := protocol.RolloutHost{ServerID: b.c.local.serverID, Name: "x", State: protocol.RolloutHostLive, Version: v2, PreviousVersion: v1}
	r.Host, r.Hosts = &local, []protocol.RolloutHost{local, {Name: "elsewhere", State: protocol.RolloutHostSkipped, Reason: "no daemon"}}
	b.hear(protocol.HookRolloutHostRolled, r)
	// The link still shows the version from before; the host did not change back.
	b.run(v1, v1, time.Second)
	evs := b.want("a rollout", protocol.HookRolloutBuildStarted, protocol.HookRolloutHostRolled)
	if got := evs[1].Rollout; evs[1].ServerID != local.ServerID || !slices.Equal(states(got.Hosts), []string{"live", "behind", "skipped"}) || !slices.Equal(numbers(got.PullRequests), []int{7}) {
		t.Errorf("event = %+v", got)
	}
	// The same event comes again with the log of the daemon when the link is back.
	b.now = b.now.Add(-time.Second)
	b.hear(protocol.HookRolloutHostRolled, r)
	b.run(v2, v1, time.Hour)
	b.want("the event again")

	r.Host = nil
	b.hear(protocol.HookRolloutWaiting, r)
	b.run(v2, v1, 0)
	b.want("the host is busy", protocol.HookRolloutWaiting)
	if cur := b.r.current(); cur == nil || cur.Version != v2 || cur.LiveEverywhere {
		t.Errorf("current = %+v", cur)
	}
	// The release is out, and the host takes it by itself.
	b.hear(protocol.HookReleasePublished, r)
	b.hear(protocol.HookReleasePublished, r)
	b.run(v2, v2, 0)
	b.run(v2, v2, time.Minute)
	evs = b.want("the release and the host", protocol.HookReleasePublished, protocol.HookRolloutHostRolled)
	if got := evs[1].Rollout; evs[1].HostName != "alpha" || !slices.Equal(states(got.Hosts), []string{"live", "live", "skipped"}) {
		t.Errorf("event = %+v", got)
	}

	// A failed host is reported by the rollout and not again when the center sees its version.
	r3 := protocol.HookRollout{Repository: "acme/app", Commit: "c3", Version: "0.2.0.3", Error: "it hangs"}
	r3.Host = &protocol.RolloutHost{ServerID: "srv-h", Name: "h", State: protocol.RolloutHostFailed, Version: v2, RolledBack: true}
	r3.Hosts = []protocol.RolloutHost{*r3.Host}
	b.hear(protocol.HookRolloutFailed, r3)
	b.run(v2, v2, time.Hour)
	if got := b.want("a failure", protocol.HookRolloutFailed)[0].Rollout; !slices.Equal(states(got.Hosts), []string{"behind", "failed"}) || !strings.Contains(got.Summary, "it hangs") {
		t.Errorf("event = %+v", got)
	}
}

func TestControlCenterReportsAReleaseNobodyRolledOut(t *testing.T) {
	const v1, v2 = "0.2.0.1", "0.2.0.2"
	b := newRolloutBench(t, v1, v2)
	latest := v1
	b.r.latest = func(context.Context) (string, error) { return latest, nil }
	b.run(v1, v1, 0)
	latest = v2
	b.run(v1, v1, time.Minute)
	b.want("a rollout may still report it")
	b.run(v1, v1, time.Minute)
	if r := b.want("the release", protocol.HookReleasePublished)[0].Rollout; r.Version != v2 || !slices.Equal(numbers(r.PullRequests), []int{1}) || !strings.HasSuffix(r.URL, "/v"+v2) || !slices.Equal(states(r.Hosts), []string{"behind", "behind"}) {
		t.Errorf("event = %+v", r)
	}
	asked := b.asked
	b.run(v1, v1, time.Hour)
	b.want("the same release")
	if b.asked != asked {
		t.Errorf("GitHub was asked %d times about the same commits", b.asked-asked)
	}
}

func TestCompareCommits(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/repos/acme/app/compare/v1...v2") {
			t.Errorf("asked for %s", r.URL)
		}
		_ = json.NewEncoder(w).Encode(github.CommitsComparison{AheadBy: new(3), BehindBy: new(1), Commits: []*github.RepositoryCommit{
			{Commit: &github.Commit{Message: new("feat: one (#1)")}},
			{Commit: &github.Commit{Message: new("wip")}},
			{Commit: &github.Commit{Message: new("Merge pull request #2 from acme/two\n\nfix: two")}},
		}})
	}))
	defer gh.Close()
	b := newFilterBench(t, "")
	url := gh.URL + "/"
	cl, err := github.NewClient(github.WithURLs(&url, nil))
	if err != nil {
		t.Fatal(err)
	}
	b.d.pulls.mu.Lock()
	b.d.pulls.client, b.d.pulls.signInAt = cl, time.Now()
	b.d.pulls.mu.Unlock()
	got, err := b.c.rollouts.compareCommits(t.Context(), "acme/app", "v1", "v2")
	if err != nil || !slices.Equal(numbers(got.pulls), []int{2, 1}) || got.commits != 3 || !got.behind || got.pulls[0].Title != "fix: two" {
		t.Errorf("range = %+v, %v", got, err)
	}
}

// What a rollout records reaches the center over the link, also when the daemon there or the center is replaced in between.
func TestRolloutEventsSurviveRestarts(t *testing.T) {
	center, cl, events := startControlCenter(t, "")
	home := t.TempDir()
	host := startMockDaemon(t, home, "127.0.0.1:0")
	watched := addControlHost(t, center, cl, "alpha", host)
	next := func(what, commit string) protocol.HookEvent {
		t.Helper()
		return nextControlEvent(t, events, what, func(ev protocol.HookEvent) bool {
			if ev.Rollout != nil && ev.Rollout.Commit != commit {
				t.Errorf("%s: got %s of %s", what, ev.Type, ev.Rollout.Commit)
			}
			return ev.Rollout != nil
		})
	}
	tell := func(commit string) {
		t.Helper()
		if err := rolloutlog.Append(home, protocol.HookRolloutBuildStarted, protocol.HookRollout{Commit: commit}); err != nil {
			t.Fatal(err)
		}
	}
	tell("one")
	if ev := next("an event over the link", "one"); ev.HostName != "alpha" || ev.ServerID != host.ServerID() || ev.Rollout.Summary != "Building one." {
		t.Errorf("event = %+v", ev)
	}
	addr := host.Addr()
	host.Close()
	tell("two")
	startMockDaemon(t, home, addr)
	waitFor(t, 60*time.Second, "the host to be back", watched)
	next("what was recorded while the daemon was away", "two")
	tell("three")
	next("the next one, and nothing twice", "three")
}
