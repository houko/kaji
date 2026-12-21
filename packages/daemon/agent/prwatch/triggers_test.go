//go:build !js

package prwatch

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// memTriggerStore stands in for the daemon's SQLite trigger state.
type memTriggerStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *memTriggerStore) load(id string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.data[id]
	return b, ok, nil
}

func (m *memTriggerStore) save(id string, b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[id] = b
	return nil
}

func (m *memTriggerStore) del(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, id)
	return nil
}

type firedLog struct {
	mu  sync.Mutex
	evs []protocol.ScheduleRunTrigger
}

func (f *firedLog) add(_ string, ev protocol.ScheduleRunTrigger) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.evs = append(f.evs, ev)
}

func (f *firedLog) list() []protocol.ScheduleRunTrigger {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]protocol.ScheduleRunTrigger(nil), f.evs...)
}

func newTestTriggers(t *testing.T, forge *fakeForge, mem *memTriggerStore, fired *firedLog) (*Triggers, *git.ChangeRequestPoller) {
	t.Helper()
	poller := git.NewChangeRequestPoller()
	poller.Interval = 20 * time.Millisecond
	poller.Tick = 5 * time.Millisecond
	poller.Start()
	t.Cleanup(poller.Stop)
	tr := NewTriggers(TriggerDeps{Poller: poller, Read: forge.read, Load: mem.load, Save: mem.save, Delete: mem.del, Fire: fired.add})
	t.Cleanup(tr.Close)
	return tr, poller
}

func openPR() protocol.ChangeRequestSnapshot {
	return protocol.ChangeRequestSnapshot{ChangeRequestStatus: protocol.ChangeRequestStatus{State: "open", HeadSha: "aaa", ChecksState: "pending"}}
}

func TestTriggerFiresOnlyOnChosenChange(t *testing.T) {
	forge := &fakeForge{snap: openPR()}
	mem := &memTriggerStore{data: map[string][]byte{}}
	fired := &firedLog{}
	tr, poller := newTestTriggers(t, forge, mem, fired)

	tr.Set("sched-ci", prURL, protocol.PRChangeCI)
	tr.Set("sched-merged", prURL, protocol.PRChangeMerged)
	waitFor(t, "baseline", func() bool {
		b, ok, _ := mem.load("sched-ci")
		return ok && containsBaselined(b)
	})
	if len(fired.list()) != 0 {
		t.Fatalf("baseline fired: %+v", fired.list())
	}

	// A review does not wake a CI trigger; checks turning green do.
	forge.set(func(s *protocol.ChangeRequestSnapshot) {
		s.Activity = []protocol.ChangeRequestActivity{{ID: "r1", Kind: "review", URL: prURL + "#r1"}}
	})
	time.Sleep(120 * time.Millisecond)
	if n := len(fired.list()); n != 0 {
		t.Fatalf("review fired %d triggers", n)
	}
	forge.set(func(s *protocol.ChangeRequestSnapshot) { s.ChecksState = "passed" })
	waitFor(t, "ci trigger", func() bool { return len(fired.list()) == 1 })
	ev := fired.list()[0]
	if ev.Source != protocol.ScheduleTriggerPR || ev.Action != protocol.PRChangeCI || ev.Repository != "acme/widgets" || ev.Number != 42 || ev.HeadSha != "aaa" || ev.URL != prURL {
		t.Fatalf("ci event: %+v", ev)
	}

	// Merging fires the merge trigger, and a closed change request stops polling.
	forge.set(func(s *protocol.ChangeRequestSnapshot) { s.State = "merged" })
	waitFor(t, "merge trigger", func() bool { return len(fired.list()) == 2 })
	if ev := fired.list()[1]; ev.Action != protocol.PRChangeMerged {
		t.Fatalf("merge event: %+v", ev)
	}
	waitFor(t, "unobserve", func() bool { return !poller.Observed(triggerPollKey("sched-merged")) })

	tr.Remove("sched-ci")
	if _, ok, _ := mem.load("sched-ci"); ok {
		t.Fatal("removed trigger kept its state")
	}
}

func TestTriggerKeepsBaselineAcrossRestart(t *testing.T) {
	forge := &fakeForge{snap: openPR()}
	mem := &memTriggerStore{data: map[string][]byte{}}
	fired := &firedLog{}
	tr, _ := newTestTriggers(t, forge, mem, fired)
	tr.Set("sched-any", prURL, protocol.PRChangeAny)
	waitFor(t, "baseline", func() bool { b, ok, _ := mem.load("sched-any"); return ok && containsBaselined(b) })
	tr.Close()

	// A comment lands while the daemon is down; the restarted trigger still sees it.
	forge.set(func(s *protocol.ChangeRequestSnapshot) {
		s.Activity = []protocol.ChangeRequestActivity{{ID: "c1", Kind: "comment", URL: prURL + "#c1"}}
	})
	tr2, _ := newTestTriggers(t, forge, mem, fired)
	tr2.Set("sched-any", prURL, protocol.PRChangeAny)
	waitFor(t, "fire after restart", func() bool { return len(fired.list()) == 1 })
	if ev := fired.list()[0]; ev.Action != protocol.PRChangeReview {
		t.Fatalf("event: %+v", ev)
	}
}

func containsBaselined(b []byte) bool { return strings.Contains(string(b), `"baselined":true`) }
