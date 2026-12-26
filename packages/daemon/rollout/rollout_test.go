//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeNode answers with the next of its results, and then with the last one again.
type fakeNode struct {
	id      string
	results []Result
	calls   []string
}

func (n *fakeNode) ID() string   { return n.id }
func (n *fakeNode) Name() string { return n.id }
func (n *fakeNode) Roll(_ context.Context, b Build, retry bool) Result {
	call := b.Commit
	if retry {
		call += " new"
	}
	n.calls = append(n.calls, call)
	r := n.results[0]
	if len(n.results) > 1 {
		n.results = n.results[1:]
	}
	return r
}

type fixture struct {
	head   string
	builds []string
	nodes  []Node
	// errors of the functions
	headErr, fetchErr, buildErr error
	start                       time.Time
	builtAt                     []time.Duration
}

func (f *fixture) runner(t *testing.T, dir string) *Runner {
	return &Runner{
		Dir: dir,
		Head: func(context.Context) (string, error) {
			// Each look at the branch starts here, after what the test changed before its pause.
			handoff.Lock()
			defer handoff.Unlock()
			return f.head, f.headErr
		},
		Fetch: func(context.Context) error { return f.fetchErr },
		Build: func(_ context.Context, commit string) (Build, error) {
			if f.buildErr != nil {
				return Build{}, f.buildErr
			}
			if !slices.Contains(f.builds, commit) {
				f.builds, f.builtAt = append(f.builds, commit), append(f.builtAt, time.Since(f.start))
			}
			return Build{Commit: commit, Version: "v-" + commit}, nil
		},
		Nodes: func(context.Context) ([]Node, error) { return f.nodes, nil },
		Log:   t.Logf,
		Poll:  10 * time.Second, Quiet: 2 * time.Minute, Limit: 10 * time.Minute, Retry: time.Minute, Check: 5 * time.Minute,
	}
}

// watch runs fn beside a watch in dir and stops the watch after it.
func (f *fixture) watch(t *testing.T, dir string, fn func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- f.runner(t, dir).Watch(ctx) }()
	fn()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func state(t *testing.T, dir string) State {
	t.Helper()
	st, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func rolled() *fakeNode {
	return &fakeNode{id: "a", results: []Result{{Outcome: Rolled, From: "old", Version: "new"}, {Outcome: Current, Version: "new"}}}
}

func TestWatchWaitsUntilMergesPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, node := t.TempDir(), rolled()
		f := &fixture{head: "c0", nodes: []Node{node}, start: time.Now()}
		f.watch(t, dir, func() {
			pause(time.Hour)
			if len(f.builds) != 0 {
				t.Fatalf("built %v although nothing was merged", f.builds)
			}
			for _, c := range []string{"c1", "c2", "c3"} {
				f.head = c
				pause(time.Minute)
			}
			pause(3 * time.Minute)
		})
		if fmt.Sprint(f.builds) != "[c3]" {
			t.Fatalf("built %v", f.builds)
		}
		if ro := state(t, dir).Rollout; ro.Phase != PhaseDone || ro.Nodes[0].Outcome != Rolled || ro.FinishedAt == nil {
			t.Fatalf("rollout %+v", ro)
		}
	})
}

func TestWatchDoesNotWaitForeverWhileMergesKeepComing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fixture{head: "c0", nodes: []Node{rolled()}, start: time.Now()}
		f.watch(t, t.TempDir(), func() {
			pause(time.Second)
			for i := range 11 {
				f.head = fmt.Sprintf("m%d", i)
				pause(time.Minute)
			}
		})
		if len(f.builds) != 1 || f.builtAt[0] < 10*time.Minute || f.builtAt[0] > 11*time.Minute {
			t.Fatalf("built %v at %v", f.builds, f.builtAt)
		}
	})
}

func TestWatchPicksUpWhatWasMergedWhileItWasDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		f := &fixture{head: "c0", nodes: []Node{rolled()}}
		f.watch(t, dir, func() { pause(time.Minute) })
		f.head = "c1"
		// It stops again while c1 waits, and the commit is not forgotten.
		f.watch(t, dir, func() { pause(time.Minute) })
		if p := state(t, dir).Pending; p == nil || p.Commit != "c1" || len(f.builds) != 0 {
			t.Fatalf("pending %+v, built %v", p, f.builds)
		}
		f.watch(t, dir, func() { pause(3 * time.Minute) })
		if fmt.Sprint(f.builds) != "[c1]" {
			t.Fatalf("built %v", f.builds)
		}
	})
}

func TestFailedNodeStopsTheRollout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		bad := &fakeNode{id: "bad", results: []Result{{Outcome: Failed, Detail: "crashed"}, {Outcome: Rolled}, {Outcome: Current}}}
		last := rolled()
		f := &fixture{head: "c0", nodes: []Node{bad, last}}
		f.watch(t, dir, func() {
			pause(time.Second)
			f.head = "c1"
			pause(time.Hour)
			if ro := state(t, dir).Rollout; ro.Phase != PhaseFailed || !strings.Contains(ro.Error, "bad: crashed") || len(bad.calls) != 1 || len(last.calls) != 0 {
				t.Fatalf("rollout %+v, calls %v %v", ro, bad.calls, last.calls)
			}
			// It is tried again only on request.
			if err := Request(dir); err != nil {
				t.Fatal(err)
			}
			pause(time.Minute)
		})
		if ro := state(t, dir).Rollout; ro.Phase != PhaseDone || bad.calls[1] != "c1 new" || len(last.calls) != 1 {
			t.Fatalf("rollout %+v, calls %v %v", ro, bad.calls, last.calls)
		}
	})
}

func TestBusyNodeIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		busy := &fakeNode{id: "busy", results: []Result{{Outcome: Waiting}, {Outcome: Waiting}, {Outcome: Rolled}, {Outcome: Current}}}
		other := rolled()
		other.id = "other"
		f := &fixture{head: "c0", nodes: []Node{busy, other}}
		f.watch(t, dir, func() {
			pause(time.Second)
			f.head = "c1"
			pause(2*time.Minute + 30*time.Second)
			if ro := state(t, dir).Rollout; ro.Phase != PhaseWaiting || ro.Nodes[1].Outcome != Rolled {
				t.Fatalf("rollout %+v", ro)
			}
			pause(3 * time.Minute)
		})
		if ro := state(t, dir).Rollout; ro.Phase != PhaseDone || ro.Nodes[0].Outcome != Rolled || ro.Nodes[1].Outcome != Rolled {
			t.Fatalf("rollout %+v", ro)
		}
		// The answer to the first try may have got lost, so only that one is new to the node.
		if fmt.Sprint(busy.calls[:3]) != "[c1 new c1 c1]" {
			t.Fatalf("calls %q", busy.calls)
		}
	})
}

func TestFinishedRolloutIsChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		// The node crashes after the rollout and goes back by itself.
		node := &fakeNode{id: "a", results: []Result{{Outcome: Rolled}, {Outcome: Current}, {Outcome: Failed, Detail: "went back"}}}
		f := &fixture{head: "c0", nodes: []Node{node}}
		f.watch(t, dir, func() {
			pause(time.Second)
			f.head = "c1"
			pause(time.Hour)
		})
		if ro := state(t, dir).Rollout; ro.Phase != PhaseFailed || len(node.calls) != 3 {
			t.Fatalf("rollout %+v, calls %v", ro, node.calls)
		}
	})
}

func TestBuildAndFetchFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, node := t.TempDir(), rolled()
		f := &fixture{head: "c0", nodes: []Node{node}, fetchErr: errors.New("offline")}
		f.watch(t, dir, func() {
			pause(time.Second)
			f.head = "c1"
			pause(10 * time.Minute)
			if st := state(t, dir); st.Pending == nil || st.Rollout != nil {
				t.Fatalf("a commit that could not be fetched: %+v", st)
			}
			f.fetchErr, f.buildErr = nil, errors.New("does not compile")
			pause(time.Minute)
			if st := state(t, dir); st.Pending != nil || st.Rollout.Phase != PhaseFailed || len(node.calls) != 0 {
				t.Fatalf("a commit that does not compile: %+v, calls %v", st, node.calls)
			}
			f.head, f.buildErr = "c2", nil
			pause(3 * time.Minute)
		})
		if ro := state(t, dir).Rollout; ro.Commit != "c2" || ro.Phase != PhaseDone {
			t.Fatalf("rollout %+v", ro)
		}
	})
}

func TestNowRollsTheHeadOut(t *testing.T) {
	dir := t.TempDir()
	f := &fixture{head: "c0", nodes: []Node{rolled()}}
	ro, err := f.runner(t, dir).Now(t.Context())
	if err != nil || ro.Commit != "c0" || ro.Phase != PhaseDone {
		t.Fatalf("%+v, %v", ro, err)
	}
}

func TestLockAllowsOneRollout(t *testing.T) {
	dir := t.TempDir()
	lock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); !errors.Is(err, config.ErrDaemonRunning) {
		t.Fatalf("second lock: %v", err)
	}
	lock.Release()
	if lock, err = Lock(dir); err != nil {
		t.Fatal(err)
	}
	lock.Release()
}

func TestNodesSkipHostsThatTakeNoBuild(t *testing.T) {
	nodes := Nodes([]protocol.ConnectedHost{
		{ID: "off", Name: "off", URL: "ssh://off", Disabled: true},
		{ID: "ws", Name: "ws", URL: "ws://192.0.2.1:6777"},
		{ID: "ok", Name: "ok", URL: "ssh://user@box:2222"},
	}, NodeOptions{})
	if len(nodes) != 4 || nodes[0].ID() != "local" {
		t.Fatalf("nodes %+v", nodes)
	}
	for _, n := range nodes[1:3] {
		if r := n.Roll(t.Context(), Build{}, true); r.Outcome != Skipped || r.Detail == "" {
			t.Errorf("%s: %+v", n.Name(), r)
		}
	}
	if n := nodes[3].(sshNode); n.skip != "" {
		t.Errorf("an SSH host is skipped: %s", n.skip)
	}
}

func TestHostsReceiveAReleaseFromThisComputer(t *testing.T) {
	for want, target := range map[bool]Target{true: &promoter{}, false: &fakeTarget{}} {
		nodes := Nodes([]protocol.ConnectedHost{{ID: "ok", URL: "ssh://box"}}, NodeOptions{Target: target})
		if got := nodes[1].(sshNode).opts.Target == nil; got != want {
			t.Errorf("%T: over SSH is %v, want %v", target, got, want)
		}
	}
}

func TestResultSurvivesALoginBanner(t *testing.T) {
	want := Result{Outcome: Rolled, From: "1", Version: "2", Detail: "a \"b\"\nc"}
	got, err := ParseResult("Welcome!\r\n" + FormatResult(want) + "\r\nbye\n")
	if err != nil || got != want {
		t.Fatalf("%+v, %v", got, err)
	}
	if _, err := ParseResult("Welcome!\n"); err == nil {
		t.Fatal("no result was accepted")
	}
}

func TestLoadStateRejectsADamagedFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(statePath(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadState(dir); err == nil {
		t.Fatal("a damaged state was accepted")
	}
}

// handoff tells the race detector that the watch reads the fixture after the test wrote it, which fake time alone does not.
var handoff sync.Mutex

// pause lets fake time pass and the watch finish what was due, so that the test can look at the fixture and change it.
func pause(d time.Duration) {
	handoff.Lock()
	handoff.Unlock() //nolint:staticcheck // only the order counts
	time.Sleep(d)
	synctest.Wait()
}
