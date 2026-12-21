//go:build !js

package prwatch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const prURL = "https://github.com/acme/widgets/pull/42"

type fakeForge struct {
	mu   sync.Mutex
	snap protocol.ChangeRequestSnapshot
}

func (f *fakeForge) set(fn func(*protocol.ChangeRequestSnapshot)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.snap)
}

func (f *fakeForge) read(context.Context, string, string) (protocol.ChangeRequestSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := f.snap
	cp.Checks = append([]protocol.ChangeRequestCheck(nil), f.snap.Checks...)
	cp.Activity = append([]protocol.ChangeRequestActivity(nil), f.snap.Activity...)
	return cp, nil
}

type inbox struct {
	mu   sync.Mutex
	msgs map[string][]string
}

func (b *inbox) deliver(agentID, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.msgs == nil {
		b.msgs = map[string][]string{}
	}
	b.msgs[agentID] = append(b.msgs[agentID], text)
	return nil
}

func (b *inbox) get(agentID string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.msgs[agentID]...)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func newTestWatches(t *testing.T, home string, forge *fakeForge, box *inbox, active map[string]bool) (*Watches, *git.ChangeRequestPoller) {
	t.Helper()
	poller := git.NewChangeRequestPoller()
	poller.Interval = 30 * time.Millisecond
	poller.Tick = 5 * time.Millisecond
	poller.Start()
	t.Cleanup(poller.Stop)
	var mu sync.Mutex
	w := New(Deps{
		HomeDir: home,
		Poller:  poller,
		Read:    forge.read,
		IsActive: func(id string) bool {
			mu.Lock()
			defer mu.Unlock()
			return active[id]
		},
		Deliver:      box.deliver,
		DigestWindow: 80 * time.Millisecond,
	})
	t.Cleanup(w.Close)
	return w, poller
}

func openSnapshot() protocol.ChangeRequestSnapshot {
	return protocol.ChangeRequestSnapshot{
		ChangeRequestStatus: protocol.ChangeRequestStatus{
			State:       "open",
			HeadSha:     "aaa",
			ChecksState: "pending",
			Checks:      []protocol.ChangeRequestCheck{{ID: "c1", Name: "build", State: "pending"}},
		},
		Activity: []protocol.ChangeRequestActivity{{ID: "old", Kind: "comment", URL: prURL + "#old"}},
	}
}

func TestWatchesDigestChangesAndStopOnMerge(t *testing.T) {
	home := t.TempDir()
	forge := &fakeForge{snap: openSnapshot()}
	box := &inbox{}
	w, poller := newTestWatches(t, home, forge, box, map[string]bool{"agent-a": true, "agent-b": true})

	sub, err := w.Subscribe(context.Background(), "agent-a", "https://GitHub.com/Acme/Widgets/pull/42#issuecomment-1")
	if err != nil {
		t.Fatal(err)
	}
	if !sub.Subscribed || sub.URL != prURL || sub.State != "open" {
		t.Fatalf("subscription: %+v", sub)
	}
	if _, err := w.Subscribe(context.Background(), "agent-b", prURL); err != nil {
		t.Fatal(err)
	}
	if got := len(w.List("")); got != 2 {
		t.Fatalf("watches = %d", got)
	}
	if _, err := w.Subscribe(context.Background(), "agent-gone", prURL); err == nil {
		t.Fatal("inactive agents must not subscribe")
	}

	// A failing check and a new review land in one digest per watcher; the pre-existing comment is baseline, not news.
	forge.set(func(s *protocol.ChangeRequestSnapshot) {
		s.Checks = []protocol.ChangeRequestCheck{{ID: "c1", Name: "build", State: "failed", URL: "https://ci.example/1"}}
		s.ChecksState = "failed"
		s.Activity = append(s.Activity, protocol.ChangeRequestActivity{ID: "r1", Kind: "review", URL: prURL + "#r1"})
	})
	waitFor(t, "digest", func() bool { return len(box.get("agent-a")) == 1 && len(box.get("agent-b")) == 1 })
	msg := box.get("agent-a")[0]
	for _, want := range []string{"Kaji change request update for " + prURL, `Check failed on aaa: "build" (https://ci.example/1)`, "New review: " + prURL + "#r1"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("digest missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "#old") {
		t.Fatalf("baseline activity reported as new:\n%s", msg)
	}

	// agent-b leaves; a passing run and the merge reach agent-a only, and the merged PR stops being watched.
	if res, err := w.Unsubscribe("agent-b", prURL); err != nil || !res.Removed {
		t.Fatalf("unsubscribe: %+v %v", res, err)
	}
	forge.set(func(s *protocol.ChangeRequestSnapshot) {
		s.HeadSha = "bbb"
		s.Checks = []protocol.ChangeRequestCheck{{ID: "c1", Name: "build", State: "passed"}}
		s.ChecksState = "passed"
		s.State = "merged"
	})
	waitFor(t, "merge digest", func() bool { return len(box.get("agent-a")) == 2 })
	last := box.get("agent-a")[1]
	if !strings.Contains(last, "Checks passed on bbb.") || !strings.Contains(last, "Change request merged.") {
		t.Fatalf("merge digest:\n%s", last)
	}
	if len(box.get("agent-b")) != 1 {
		t.Fatalf("unsubscribed agent still received updates: %v", box.get("agent-b"))
	}
	if len(w.List("")) != 0 || poller.Observed(pollKey(prURL)) {
		t.Fatal("merged PR must not stay watched")
	}

	// A closed or merged PR is reported but not watched.
	res, err := w.Subscribe(context.Background(), "agent-a", prURL)
	if err != nil || res.Subscribed || res.State != "merged" {
		t.Fatalf("subscribe to merged PR: %+v %v", res, err)
	}
}

func TestWatchesPersistAndRestore(t *testing.T) {
	home := t.TempDir()
	forge := &fakeForge{snap: openSnapshot()}
	box := &inbox{}
	active := map[string]bool{"agent-a": true, "agent-b": true}
	w, _ := newTestWatches(t, home, forge, box, active)
	for _, id := range []string{"agent-a", "agent-b"} {
		if _, err := w.Subscribe(context.Background(), id, prURL); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	if _, err := os.Stat(filepath.Join(home, "change-request-watches.json")); err != nil {
		t.Fatal(err)
	}

	// After a restart agent-b is gone: only agent-a's watch comes back, and new activity reaches it.
	delete(active, "agent-b")
	box2 := &inbox{}
	w2, poller2 := newTestWatches(t, home, forge, box2, active)
	if err := w2.Start(); err != nil {
		t.Fatal(err)
	}
	list := w2.List("")
	if len(list) != 1 || list[0].AgentID != "agent-a" || list[0].Description != "acme/widgets #42" {
		t.Fatalf("restored watches: %+v", list)
	}
	if !poller2.Observed(pollKey(prURL)) {
		t.Fatal("restored watch is not polled")
	}
	forge.set(func(s *protocol.ChangeRequestSnapshot) {
		s.Activity = append(s.Activity, protocol.ChangeRequestActivity{ID: "c2", Kind: "comment", URL: prURL + "#c2"})
	})
	waitFor(t, "restored digest", func() bool { return len(box2.get("agent-a")) == 1 })

	// Archiving the agent removes its watches and pending updates.
	w2.Archive("agent-a")
	if len(w2.List("")) != 0 {
		t.Fatal("archived agent still watching")
	}
}

func TestWatchesUnsubscribeWithdrawsPendingDigest(t *testing.T) {
	home := t.TempDir()
	forge := &fakeForge{snap: openSnapshot()}
	box := &inbox{}
	w, _ := newTestWatches(t, home, forge, box, map[string]bool{"agent-a": true})
	w.deps.DigestWindow = time.Second
	if _, err := w.Subscribe(context.Background(), "agent-a", prURL); err != nil {
		t.Fatal(err)
	}
	forge.set(func(s *protocol.ChangeRequestSnapshot) {
		s.Activity = append(s.Activity, protocol.ChangeRequestActivity{ID: "c3", Kind: "comment", URL: prURL + "#c3"})
	})
	waitFor(t, "pending digest", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.windows[prURL] != nil
	})
	res, err := w.Unsubscribe("agent-a", prURL)
	if err != nil || !res.Removed {
		t.Fatalf("unsubscribe: %+v %v", res, err)
	}
	time.Sleep(1200 * time.Millisecond)
	if got := box.get("agent-a"); len(got) != 0 {
		t.Fatalf("withdrawn digest was delivered: %v", got)
	}
	if _, err := w.Unsubscribe("agent-a", "not a url"); err == nil {
		t.Fatal("unknown input must fail")
	}
}
