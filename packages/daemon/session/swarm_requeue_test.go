//go:build !js

package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// oneWorker opens a swarm whose first task has worker as its session at work, next to a task that stays queued so the swarm goes on.
func oneWorker(t *testing.T, m *Manager, leadID, worker string, remote *store.RemoteChild) (swarmID, taskID string) {
	t.Helper()
	sw, err := m.OpenSwarm(store.Swarm{CallerSessionID: leadID}, []store.SwarmTask{{Title: "a", Prompt: "do a"}, {Title: "b", Prompt: "do b"}})
	if err != nil {
		t.Fatal(err)
	}
	_, queued, _, _ := m.SwarmState(sw.ID)
	if !m.PlaceSwarmTask(queued[0].ID, SwarmWorker{Branch: "kaji/a", Remote: remote}) {
		t.Fatal("the task is not queued")
	}
	m.editSwarmTask(queued[0].ID, func(s *store.FinishSubscription) bool { s.ChildSessionID = worker; return true })
	m.SwarmTaskStarted(queued[0].ID)
	return sw.ID, queued[0].ID
}

func (m *Manager) taskNow(id string) store.FinishSubscription {
	m.orch.mu.RLock()
	defer m.orch.mu.RUnlock()
	return m.orch.subs[id]
}

func waitsToGoOn(m *Manager, id string) func() bool {
	return func() bool { q := m.taskNow(id).Queued; return q != nil && q.Resume && !q.Starting }
}

func eventKinds(t *testing.T, st *store.Store, title string) string {
	t.Helper()
	events, err := st.ListSwarmEvents(protocol.SwarmEventsRequest{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(events)
	var out []string
	for _, e := range events {
		if e.Title == title {
			out = append(out, string(e.Kind))
		}
	}
	return strings.Join(out, " ")
}

func restarted(t *testing.T, st *store.Store, sp *scriptedProvider) *Manager {
	t.Helper()
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(sp)
	m, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func deliver(t *testing.T, m *Manager, id, text string) {
	t.Helper()
	if _, err := m.Deliver(protocol.SendSessionMessageRequest{SessionID: id, Text: text}); err != nil {
		t.Fatal(err)
	}
}

func TestFailedWorkerWaitsLongerEveryTime(t *testing.T) {
	m, sp, st := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	w := createChild(t, m, lead.ID, "a")
	_, id := oneWorker(t, m, lead.ID, w.ID, nil)
	sp.failWith(w.ID, errors.New("connection reset"))
	deliver(t, m, w.ID, "do a")
	for i, want := range []time.Duration{30 * time.Second, time.Minute} {
		waitFor(t, "the pause", waitsToGoOn(m, id))
		sub := m.taskNow(id)
		if left := time.Until(*sub.Queued.NotBefore); sub.Retries != i+1 || left > want || left < want-20*time.Second {
			t.Fatalf("retry %d in %s", sub.Retries, left)
		}
		if err := m.ResumeSwarmTask(context.Background(), sub); err != nil {
			t.Fatal(err)
		}
		// A second attempt to let it go on does nothing.
		if err := m.ResumeSwarmTask(context.Background(), sub); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "the end", func() bool { return m.taskNow(id).Done })
	waitFor(t, "the notice", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	if got := sp.requestsFor(lead.ID)[0].Prompt; !strings.Contains(got, "Kaji tried it 3 times.") {
		t.Fatalf("the lead heard %s", got)
	}
	if n := len(sp.requestsFor(w.ID)); n != 3 {
		t.Fatalf("%d turns", n)
	}
	if got := eventKinds(t, st, "a"); got != "queued started retry resumed retry resumed failed" {
		t.Fatalf("log: %s", got)
	}
}

func TestErrorsThatOnlyRepeatAreNotTriedAgain(t *testing.T) {
	for _, text := range []string{
		"Stuck repeating the same call: Bash",
		"You've hit your usage limit. Try again at 5pm.",
		"Your credit balance is too low to access the Anthropic API",
		"prompt is too long: 210000 tokens > 200000 maximum",
	} {
		m, sp, st := newOrchestrationManager(t)
		lead := createChild(t, m, "", "Lead")
		w := createChild(t, m, lead.ID, "a")
		_, id := oneWorker(t, m, lead.ID, w.ID, nil)
		sp.failWith(w.ID, errors.New(text))
		deliver(t, m, w.ID, "do a")
		waitSettled(t, m, w.ID)
		time.Sleep(30 * time.Millisecond)
		if sub := m.taskNow(id); sub.Queued != nil || sub.Retries != 0 || strings.Contains(eventKinds(t, st, "a"), "retry") {
			t.Errorf("%q: tried again: %+v", text, sub)
		}
	}
}

func TestSomebodyElseGivesAWaitingWorkerWork(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	w := createChild(t, m, lead.ID, "a")
	swarmID, id := oneWorker(t, m, lead.ID, w.ID, nil)
	sp.failWith(w.ID, errors.New("connection reset"))
	deliver(t, m, w.ID, "do a")
	waitFor(t, "the pause", waitsToGoOn(m, id))
	stale := m.taskNow(id)

	sp.failWith(w.ID, nil)
	sp.gate(w.ID)
	deliver(t, m, w.ID, "try it like this")
	waitFor(t, "it to count as at work", func() bool { _, _, running, _ := m.SwarmState(swarmID); return len(running) == 1 })
	if err := m.ResumeSwarmTask(context.Background(), stale); err != nil {
		t.Fatal(err)
	}
	sp.release(w.ID)
	waitFor(t, "the end", func() bool { return m.taskNow(id).Done })
	if n := len(sp.requestsFor(w.ID)); n != 2 {
		t.Fatalf("%d turns", n)
	}
}

func TestPausedWorkerGoesBackToTheQueue(t *testing.T) {
	m, sp, st := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	w := createChild(t, m, lead.ID, "a")
	_, id := oneWorker(t, m, lead.ID, w.ID, nil)
	if m.PauseSwarmTask(context.Background(), m.taskNow(id)) {
		t.Fatal("paused a worker without a turn")
	}
	sp.gate(w.ID)
	deliver(t, m, w.ID, "do a")
	waitStarted(t, sp, w.ID)
	if !m.PauseSwarmTask(context.Background(), m.taskNow(id)) {
		t.Fatal("not paused")
	}
	waitFor(t, "the pause", waitsToGoOn(m, id))
	if sub := m.taskNow(id); sub.Retries != 0 || sub.Pausing != nil || sub.Queued.NotBefore != nil {
		t.Fatalf("%+v", sub)
	}
	waitSettled(t, m, w.ID)

	// The restarted daemon neither takes it for started nor forgets it, and lets it go on in its session.
	sp.release(w.ID)
	m = restarted(t, st, sp)
	if sub := m.taskNow(id); sub.Queued == nil || !sub.Queued.Resume || sub.ChildSessionID != w.ID {
		t.Fatalf("after the restart: %+v", sub)
	}
	if err := m.ResumeSwarmTask(context.Background(), m.taskNow(id)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the end", func() bool { return m.taskNow(id).Done })
	if len(sp.requestsFor(lead.ID)) != 0 {
		t.Fatal("the lead was told of the pause")
	}

	// Somebody who stops a waiting worker ends its task.
	w = createChild(t, m, lead.ID, "c")
	_, id = oneWorker(t, m, createChild(t, m, "", "Other").ID, w.ID, nil)
	sp.gate(w.ID)
	deliver(t, m, w.ID, "do a")
	waitStarted(t, sp, w.ID)
	m.PauseSwarmTask(context.Background(), m.taskNow(id))
	waitFor(t, "the pause", waitsToGoOn(m, id))
	waitSettled(t, m, w.ID)
	_ = m.Abort(w.ID)
	waitFor(t, "the cancel", func() bool { return m.taskNow(id).Done })
}

// A worker that is let go on while its session cannot start a turn gets the message later, and then it still has to go on.
func TestWorkerGoesOnAfterItsMessageWaitedInTheQueue(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	w := createChild(t, m, lead.ID, "a")
	_, id := oneWorker(t, m, lead.ID, w.ID, nil)
	sp.gate(w.ID)
	deliver(t, m, w.ID, "do a")
	waitStarted(t, sp, w.ID)
	if !m.PauseSwarmTask(context.Background(), m.taskNow(id)) {
		t.Fatal("not paused")
	}
	waitFor(t, "the pause", waitsToGoOn(m, id))
	waitSettled(t, m, w.ID)
	sp.release(w.ID)

	m.HoldTurns(true)
	if err := m.ResumeSwarmTask(context.Background(), m.taskNow(id)); err != nil {
		t.Fatal(err)
	}
	if child, _ := m.Get(w.ID); len(child.QueuedMessages) != 1 {
		t.Fatalf("%d messages wait for the end of the hold", len(child.QueuedMessages))
	}
	m.HoldTurns(false)
	waitFor(t, "the end", func() bool { return m.taskNow(id).Done })
	if n := len(sp.requestsFor(w.ID)); n != 2 {
		t.Fatalf("%d turns", n)
	}
}

// The daemon can stop at any point of a pause or a retry, and the task is then queued or at work exactly once.
func TestSwarmStatesSurviveARestart(t *testing.T) {
	later := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	for name, c := range map[string]struct {
		edit   func(*store.FinishSubscription)
		gone   bool // the worker's session is gone
		resume bool
	}{
		"waits out an error": {edit: func(s *store.FinishSubscription) {
			t := *s.Task
			t.Resume, t.NotBefore, s.Queued, s.Retries = true, &later, &t, 1
		}, resume: true},
		"was about to go on": {edit: func(s *store.FinishSubscription) {
			t := *s.Task
			t.Resume, t.Starting, s.Queued = true, true, &t
		}, resume: true},
		"was being paused": {edit: func(s *store.FinishSubscription) { s.Pausing = new(time.Now()) }, resume: true},
		"its session is gone": {edit: func(s *store.FinishSubscription) {
			t := *s.Task
			t.Resume, s.Queued = true, &t
			s.ChildSessionID = "se-gone"
		}, gone: true},
	} {
		t.Run(name, func(t *testing.T) {
			m, sp, st := newOrchestrationManager(t)
			lead := createChild(t, m, "", "Lead")
			w := createChild(t, m, lead.ID, "a")
			swarmID, id := oneWorker(t, m, lead.ID, w.ID, nil)
			m.editSwarmTask(id, func(s *store.FinishSubscription) bool { c.edit(s); return true })
			before := m.taskNow(id)
			m = restarted(t, st, sp)
			_, queued, running, done := m.SwarmState(swarmID)
			if len(queued) != 2 || len(running) != 0 || done != 0 {
				t.Fatalf("%d queued, %d at work, %d done", len(queued), len(running), done)
			}
			sub := m.taskNow(id)
			if sub.Queued.Resume != c.resume || sub.Queued.Starting || sub.Pausing != nil || (sub.ChildSessionID == before.ChildSessionID) == c.gone {
				t.Fatalf("%+v %+v", sub, sub.Queued)
			}
			if before.Queued != nil && before.Queued.NotBefore != nil && (sub.Queued.NotBefore == nil || !sub.Queued.NotBefore.Equal(later)) {
				t.Fatalf("not before %v", sub.Queued.NotBefore)
			}
		})
	}
}

// farWorker is a worker on another host that the test puts into a state.
type farWorker struct {
	mu   sync.Mutex
	err  error
	res  protocol.WaitForFinishResponse
	sent []protocol.SendSessionMessageRequest
}

func (h *farWorker) IsLocal(id string) bool { return id == "" }
func (h *farWorker) Call(_ context.Context, _, msg string, req, out any) error {
	time.Sleep(time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err != nil {
		return h.err
	}
	running := protocol.WaitForFinishResponse{TimedOut: true, Session: protocol.SessionSnapshot{ID: "se-far", Status: protocol.SessionStatusRunning, ActiveTurnID: "t"}}
	switch msg {
	case protocol.MsgWaitForFinishReq:
		*out.(*protocol.WaitForFinishResponse) = h.res
	case protocol.MsgSendSessionMsgReq:
		h.sent = append(h.sent, req.(protocol.SendSessionMessageRequest))
		h.res = running
	case protocol.MsgAbortSessionReq:
		h.res = protocol.WaitForFinishResponse{Canceled: true, Session: protocol.SessionSnapshot{ID: "se-far", Status: protocol.SessionStatusIdle}}
	}
	return nil
}

func (h *farWorker) set(status protocol.SessionStatus, lastError string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.err = err
	h.res = protocol.WaitForFinishResponse{TimedOut: status == protocol.SessionStatusRunning, LastMessage: "far work", Session: protocol.SessionSnapshot{ID: "se-far", Status: status, LastError: lastError}}
	if status == protocol.SessionStatusRunning {
		h.res.Session.ActiveTurnID = "t"
	}
}

func (h *farWorker) messages() []protocol.SendSessionMessageRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.sent)
}

func TestRemoteWorkerIsPausedAndTriedAgain(t *testing.T) {
	m, sp, st := newOrchestrationManager(t)
	m.orch.remotePoll = time.Millisecond
	host := &farWorker{}
	host.set(protocol.SessionStatusRunning, "", nil)
	m.SetRemoteSessions(host)
	lead := createChild(t, m, "", "Lead")
	_, id := oneWorker(t, m, lead.ID, "kaji-far/se-far", &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far", Title: "a"})

	if !m.PauseSwarmTask(context.Background(), m.taskNow(id)) {
		t.Fatal("not paused")
	}
	waitFor(t, "the pause", waitsToGoOn(m, id))
	// Its idle session is not taken for a finished one.
	time.Sleep(30 * time.Millisecond)
	if !waitsToGoOn(m, id)() {
		t.Fatalf("%+v", m.taskNow(id))
	}
	resume := func(n int) {
		t.Helper()
		if err := m.ResumeSwarmTask(context.Background(), m.taskNow(id)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Millisecond)
		if sub := m.taskNow(id); len(host.messages()) != n || sub.Queued != nil || sub.Done {
			t.Fatalf("%d messages, %+v", len(host.messages()), sub)
		}
	}
	resume(1)
	host.set(protocol.SessionStatusError, "connection reset", nil)
	waitFor(t, "the retry", waitsToGoOn(m, id))
	if sub := m.taskNow(id); sub.Retries != 1 || sub.Queued.NotBefore == nil {
		t.Fatalf("%+v", sub)
	}
	resume(2)
	if s := host.messages(); s[0].ClientMessageID == s[1].ClientMessageID || !strings.Contains(s[1].Text, "do a") {
		t.Fatalf("messages: %+v", s)
	}
	host.set(protocol.SessionStatusIdle, "", nil)
	waitFor(t, "the end", func() bool { return m.taskNow(id).Done })
	if got := eventKinds(t, st, "a"); got != "queued started preempted resumed retry resumed finished" {
		t.Fatalf("log: %s", got)
	}
	if len(sp.requestsFor(lead.ID)) != 0 {
		t.Fatal("the lead heard before all were done")
	}
}

func TestTaskOfALostHostStartsOverElsewhere(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		m, sp, _ := newOrchestrationManager(t)
		m.orch.remotePoll, m.orch.followLimit = time.Millisecond, 20*time.Millisecond
		lead := createChild(t, m, "", "Lead")
		_, id := oneWorker(t, m, lead.ID, "kaji-far/se-far", &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far", Title: "a"})
		if pinned {
			m.editSwarmTask(id, func(s *store.FinishSubscription) bool { t := *s.Task; t.Host = "far"; s.Task = &t; return true })
		}
		host := &farWorker{}
		host.set(protocol.SessionStatusRunning, "", errors.New("connected host is not online"))
		m.SetRemoteSessions(host)
		if pinned {
			waitFor(t, "the end", func() bool { return m.taskNow(id).Done })
			continue
		}
		waitFor(t, "the task to be queued", func() bool { return m.taskNow(id).Queued != nil })
		sub := m.taskNow(id)
		if sub.Queued.Resume || sub.Remote != nil || sub.Branch != "" || sub.Retries != 1 || strings.Contains(sub.ChildSessionID, "se-far") {
			t.Fatalf("%+v %+v", sub, sub.Queued)
		}
		w := createChild(t, m, lead.ID, "again")
		m.PlaceSwarmTask(id, SwarmWorker{Branch: "kaji/a-2"})
		m.editSwarmTask(id, func(s *store.FinishSubscription) bool { s.ChildSessionID = w.ID; return true })
		m.SwarmTaskStarted(id)
		deliver(t, m, w.ID, "do a")
		waitFor(t, "the end", func() bool { return m.taskNow(id).Done })
		if got := m.taskNow(id).Report; !strings.Contains(got, "kaji/a-2") || !strings.Contains(got, "An earlier attempt may be left on branch kaji/a on far.") {
			t.Fatalf("report: %s", got)
		}
		if len(sp.requestsFor(lead.ID)) != 0 {
			t.Fatal("the lead was told")
		}
	}
}
