//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type toldEvents struct {
	mu     sync.Mutex
	events []protocol.HookRollout
	types  []string
}

func (l *toldEvents) runner(r *Runner) *Runner {
	r.Repository = "acme/app"
	r.Changes = func(_ context.Context, from, to string) ([]protocol.RolloutPullRequest, int, error) {
		return []protocol.RolloutPullRequest{{Number: 7, Title: from + ".." + to}}, 1, nil
	}
	r.Tell = func(eventType string, ev protocol.HookRollout) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.types, l.events = append(l.types, eventType), append(l.events, ev)
	}
	return r
}

func (l *toldEvents) want(t *testing.T, what string, types ...string) []protocol.HookRollout {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !slices.Equal(l.types, types) {
		t.Fatalf("%s: events %v, want %v", what, l.types, types)
	}
	events := l.events
	l.types, l.events = nil, nil
	return events
}

func watchWith(t *testing.T, r *Runner, fn func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.Watch(ctx) }()
	fn()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRolloutTellsHowItGoes(t *testing.T) {
	const started, built, rolledIn, waiting, done, failed = protocol.HookRolloutBuildStarted, protocol.HookRolloutBuildFailed, protocol.HookRolloutHostRolled, protocol.HookRolloutWaiting, protocol.HookRolloutDone, protocol.HookRolloutFailed
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		took := func(v string) []Result {
			return []Result{{Outcome: Rolled, From: "old", Version: v}, {Outcome: Current, Version: v}}
		}
		a := &fakeNode{id: "a", results: took("v-c1")}
		laptop := &fakeNode{id: "laptop", results: []Result{{Outcome: Waiting, Detail: "out of reach"}}}
		f := &fixture{head: "c0", nodes: []Node{a, laptop}}
		told := &toldEvents{}
		watchWith(t, told.runner(f.runner(t, dir)), func() {
			pause(time.Second)
			f.head = "c1"
			pause(time.Hour)
			evs := told.want(t, "one host is away", started, rolledIn, waiting)
			if p := evs[0].PullRequests; evs[0].Commit != "c1" || len(p) != 1 || p[0].Title != "..c1" {
				t.Errorf("the build brings %+v", evs[0])
			}
			if h := evs[1].Host; h.Name != "a" || h.Version != "v-c1" || h.PreviousVersion != "old" || len(evs[1].Hosts) != 2 || evs[1].Hosts[1].State != protocol.RolloutHostWaiting {
				t.Errorf("host event = %+v", evs[1])
			}
			if h := evs[2].Hosts; h[0].State != protocol.RolloutHostLive || h[1].Reason != "out of reach" {
				t.Errorf("waiting = %+v", evs[2])
			}
			// The answer of the laptop got lost: at the next try it has the build.
			laptop.results = []Result{{Outcome: Current, Version: "v-c1"}}
			pause(time.Hour)
			if end := told.want(t, "the laptop is back", rolledIn, done)[1]; end.FinishedAt == nil || len(end.Nodes) != 2 || end.Nodes[1].Name != "laptop" || end.Nodes[1].Outcome != "current" || end.Nodes[1].Version != "v-c1" {
				t.Errorf("done = %+v", end)
			}
			// Away again for a while, a host is no news.
			laptop.results = []Result{{Outcome: Waiting}, {Outcome: Current, Version: "v-c1"}}
			pause(time.Hour)
			if len(told.types) > 1 {
				t.Errorf("a host that was away: %v", told.types)
			}
			told.types, told.events = nil, nil
		})

		// The next one stops at a host that goes back, and what it brings is counted from the last one that reached all.
		a.results = []Result{{Outcome: Failed, From: "v-c1", Version: "v-c1", Detail: "it hangs"}}
		watchWith(t, told.runner(f.runner(t, dir)), func() {
			f.head = "c2"
			pause(time.Hour)
			evs := told.want(t, "a host failed", started, failed)
			if h := evs[1].Host; evs[1].Error != "it hangs" || !h.RolledBack || h.Version != "v-c1" || len(evs[1].Hosts) != 2 {
				t.Errorf("failed = %+v", evs[1])
			}
			f.buildErr = errors.New("does not compile")
			f.head = "c3"
			pause(time.Hour)
			evs = told.want(t, "a broken build", started, built)
			if evs[1].Error != "does not compile" || evs[1].PullRequests[0].Title != "c1..c3" {
				t.Errorf("build failed = %+v", evs[1])
			}
		})
	})
}

// A node that keeps a version of its own may lack what was rolled out, so the next rollout still brings it.
func TestANodeWithAnotherVersionDoesNotCountAsReached(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := &fakeNode{id: "a", results: []Result{{Outcome: Current, Version: "v-c0"}}}
		f := &fixture{head: "c0", nodes: []Node{node}}
		told := &toldEvents{}
		watchWith(t, told.runner(f.runner(t, t.TempDir())), func() {
			pause(time.Second)
			f.head = "c1"
			pause(time.Hour)
			if done := told.want(t, "a newer version runs", protocol.HookRolloutBuildStarted, protocol.HookRolloutDone)[1]; done.Hosts[0].State != protocol.RolloutHostUnknown {
				t.Errorf("done = %+v", done)
			}
			f.head = "c2"
			pause(time.Hour)
			if next := told.want(t, "the next one", protocol.HookRolloutBuildStarted, protocol.HookRolloutDone)[0]; next.PullRequests[0].Title != "..c2" {
				t.Errorf("the next one brings %+v", next.PullRequests)
			}
		})
	})
}

func TestAnUploadThatIsTriedAgainIsToldOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fixture{head: "c0", nodes: []Node{rolled()}}
		told := &toldEvents{}
		r := told.runner(f.runner(t, t.TempDir()))
		r.Target = &brokenTarget{}
		watchWith(t, r, func() {
			pause(time.Second)
			f.head = "c1"
			pause(time.Hour)
			told.want(t, "the upload fails for an hour", protocol.HookRolloutBuildStarted, protocol.HookRolloutWaiting)
		})
	})
}

type brokenTarget struct{ fakeTarget }

func (*brokenTarget) Upload(context.Context, Build) error { return errors.New("no route") }

func TestAReleaseIsToldWithWhatItBrings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := &fakeNode{id: "a", results: []Result{{Outcome: Rolled, Version: "v-c1"}, {Outcome: Current, Version: "v-c1"}}}
		f := &fixture{head: "c0", nodes: []Node{node}}
		told := &toldEvents{}
		r := told.runner(f.runner(t, t.TempDir()))
		r.Target = &promoter{failures: 1}
		watchWith(t, r, func() {
			pause(time.Second)
			f.head = "c1"
			pause(time.Hour)
			node.results = []Result{{Outcome: Rolled, Version: "v-c2"}, {Outcome: Current, Version: "v-c2"}}
			f.head = "c2"
			pause(time.Hour)
		})
		var titles []string
		for i, typ := range told.types {
			if ev := told.events[i]; typ == protocol.HookReleasePublished {
				titles = append(titles, ev.Version+" "+ev.PullRequests[0].Title)
			}
		}
		if want := []string{"v-c1 ..c1", "v-c2 c1..c2"}; !slices.Equal(titles, want) {
			t.Errorf("released %q, want %q", titles, want)
		}
	})
}

func TestChangesListsThePullRequests(t *testing.T) {
	dir := t.TempDir()
	s := Source{URL: "git@github.com:acme/app.git", Dir: dir}
	run := func(args ...string) string {
		t.Helper()
		out, err := git(t.Context(), s.repo(), append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if err := os.MkdirAll(filepath.Join(dir, "source.git"), 0o700); err != nil {
		t.Fatal(err)
	}
	run("init", "--quiet")
	var commits []string
	for _, m := range []string{"first", "feat: one (#1)", "a push without a pull request", "Merge pull request #2 from acme/two\n\nfix: two"} {
		run("commit", "--quiet", "--allow-empty", "-m", m)
		commits = append(commits, run("rev-parse", "HEAD"))
	}
	pulls, n, err := s.Changes(t.Context(), commits[0], commits[3])
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range pulls {
		got = append(got, fmt.Sprint(p.Number, " ", p.Title, " ", p.URL))
	}
	if want := "2 fix: two https://github.com/acme/app/pull/2,1 feat: one https://github.com/acme/app/pull/1"; strings.Join(got, ",") != want || n != 3 {
		t.Errorf("%d commits with %q", n, got)
	}
	if pulls, n, err := s.Changes(t.Context(), "", commits[1]); err != nil || n != 1 || len(pulls) != 1 || pulls[0].Number != 1 {
		t.Errorf("without a start: %+v, %d, %v", pulls, n, err)
	}
}
