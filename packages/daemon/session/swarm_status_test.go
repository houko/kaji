//go:build !js

package session

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSwarmStatusShowsEveryTaskOfTheSwarmsAtWork(t *testing.T) {
	m, _, _ := newOrchestrationManager(t)
	if got := m.SwarmStatus(); got == nil || len(got) != 0 {
		t.Fatalf("without a swarm: %#v", got)
	}
	lead := createChild(t, m, "", "Lead")
	named := createChild(t, m, lead.ID, "Named by its session")
	open := func(max int, titles ...string) (string, []store.FinishSubscription) {
		t.Helper()
		tasks := make([]store.SwarmTask, len(titles))
		for i, title := range titles {
			tasks[i] = store.SwarmTask{Title: title, Prompt: "work", Priority: i}
		}
		sw, err := m.OpenSwarm(store.Swarm{CallerSessionID: lead.ID, MaxWorkers: max}, tasks)
		if err != nil {
			t.Fatal(err)
		}
		_, queued, _, _ := m.SwarmState(sw.ID)
		// The queue is sorted by priority.
		slices.SortFunc(queued, func(a, b store.FinishSubscription) int { return a.CreatedAt.Compare(b.CreatedAt) })
		return sw.ID, queued
	}
	edit := func(sub store.FinishSubscription, fn func(*store.FinishSubscription)) {
		t.Helper()
		if !m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool { fn(s); return true }) {
			t.Fatal("no such task")
		}
	}
	first, subs := open(3, "never started", "retried", "far", "old", "over", "failed to start")
	second, _ := open(0, "later")
	next := time.Now().Add(time.Minute).UTC()

	edit(subs[0], func(s *store.FinishSubscription) {
		q := *s.Queued
		q.Waiting = "every host is over the load cap"
		s.Queued = &q
	})
	edit(subs[1], func(s *store.FinishSubscription) {
		q := *s.Queued
		q.Waiting, q.Resume, q.NotBefore = "the provider is overloaded", true, &next
		s.Queued, s.Retries, s.ChildSessionID = &q, 2, "se-retried"
	})
	edit(subs[2], func(s *store.FinishSubscription) {
		s.Task, s.Queued = s.Queued, nil
		s.Remote, s.ChildSessionID = &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far"}, "se-far@kaji-far"
	})
	// A worker that an older daemon started has no Task.
	edit(subs[3], func(s *store.FinishSubscription) { s.Queued, s.ChildSessionID = nil, named.ID })
	edit(subs[4], func(s *store.FinishSubscription) {
		s.Task, s.Queued, s.Done, s.ChildSessionID = s.Queued, nil, true, "se-over"
	})
	edit(subs[5], func(s *store.FinishSubscription) { s.Done = true })

	got := m.SwarmStatus()
	if len(got) != 2 || got[0].ID != first || got[1].ID != second || got[0].CallerSessionID != lead.ID || got[0].MaxWorkers != 3 || len(got[1].Tasks) != 1 {
		t.Fatalf("swarms: %+v", got)
	}
	want := []protocol.SwarmTaskState{
		{Title: "never started", State: protocol.SwarmStateWaiting, Reason: "every host is over the load cap"},
		{Title: "retried", State: protocol.SwarmStateWaiting, Reason: "the provider is overloaded", Priority: 1, Retries: 2, SessionID: "se-retried", NotBefore: &next},
		{Title: "far", State: protocol.SwarmStateRunning, Priority: 2, Host: "far", SessionID: "se-far@kaji-far"},
		{Title: "Named by its session", State: protocol.SwarmStateRunning, SessionID: named.ID},
		{Title: "over", State: protocol.SwarmStateDone, Priority: 4, SessionID: "se-over"},
		{Title: "failed to start", State: protocol.SwarmStateDone, Priority: 5},
	}
	if len(got[0].Tasks) != len(want) {
		t.Fatalf("%d tasks, want %d", len(got[0].Tasks), len(want))
	}
	for i, w := range want {
		w.TaskID = subs[i].ID
		if got[0].Tasks[i] != w {
			t.Errorf("task %d: got %+v, want %+v", i, got[0].Tasks[i], w)
		}
	}

	for _, sub := range subs[:4] {
		edit(sub, func(s *store.FinishSubscription) { s.Done = true })
	}
	if got := m.SwarmStatus(); len(got) != 1 || got[0].ID != second {
		t.Fatalf("a swarm with nothing left to do is listed: %+v", got)
	}
}

func TestAReservedWorkerIsNotShown(t *testing.T) {
	m, _, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	sw, err := m.OpenSwarm(store.Swarm{CallerSessionID: lead.ID}, []store.SwarmTask{{Title: "task", Prompt: "work"}})
	if err != nil {
		t.Fatal(err)
	}
	_, queued, _, _ := m.SwarmState(sw.ID)
	sub := queued[0]
	m.SetSwarmTaskWaiting(sub.ID, "every host is busy")
	if st := m.SwarmStatus()[0].Tasks[0]; st.Reason != "Every host is busy." || st.SessionID != "" {
		t.Fatalf("while it waits: %+v", st)
	}
	if !m.PlaceSwarmTask(sub.ID, SwarmWorker{Branch: "b"}) {
		t.Fatal("not placed")
	}
	if st := m.SwarmStatus()[0].Tasks[0]; st.State != protocol.SwarmStateWaiting || st.Reason != "" || st.SessionID != "" {
		t.Fatalf("while its worker starts: %+v", st)
	}
	m.SwarmTaskStarted(sub.ID)
	if st := m.SwarmStatus()[0].Tasks[0]; st.State != protocol.SwarmStateRunning || st.SessionID != sub.ChildSessionID {
		t.Fatalf("at work: %+v", st)
	}
	events, err := m.SwarmEvents(protocol.SwarmEventsRequest{SwarmID: sw.ID})
	if err != nil || len(events) != 3 {
		t.Fatalf("events = %+v, %v", events, err)
	}
	for _, e := range events {
		if want := map[bool]string{true: sub.ChildSessionID}[e.Kind == protocol.SwarmTaskStarted]; e.SessionID != want {
			t.Errorf("%s names session %q, want %q", e.Kind, e.SessionID, want)
		}
	}
}
