//go:build !js

package session

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// farHost answers for one worker on another host.
type farHost struct {
	reply atomic.Pointer[func() (protocol.WaitForFinishResponse, error)]
	asked atomic.Int32
}

func (h *farHost) IsLocal(id string) bool { return id == "" }
func (h *farHost) Call(_ context.Context, _, _ string, _, out any) error {
	h.asked.Add(1)
	time.Sleep(time.Millisecond)
	res, err := (*h.reply.Load())()
	if err == nil {
		*out.(*protocol.WaitForFinishResponse) = res
	}
	return err
}
func (h *farHost) answer(fn func() (protocol.WaitForFinishResponse, error)) { h.reply.Store(&fn) }

// openSwarm starts a swarm whose workers are placed by the test: near ones are sessions that exist.
func openSwarm(t *testing.T, m *Manager, leadID string, workers map[string]SwarmWorker, order ...string) {
	t.Helper()
	tasks := make([]store.SwarmTask, len(order))
	for i, id := range order {
		tasks[i] = store.SwarmTask{Title: id, Prompt: "work"}
	}
	sw, err := m.OpenSwarm(store.Swarm{CallerSessionID: leadID}, tasks)
	if err != nil {
		t.Fatal(err)
	}
	_, queued, _, _ := m.SwarmState(sw.ID)
	for i, sub := range queued {
		w := workers[order[i]]
		if !m.PlaceSwarmTask(sub.ID, w) {
			t.Fatal("the task is not queued")
		}
		if w.Remote == nil {
			m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool { s.ChildSessionID = order[i]; return true })
		}
		m.SwarmTaskStarted(sub.ID)
	}
}

func TestSwarmCollectsRemoteWorkerAcrossRestart(t *testing.T) {
	old, sp, st := newOrchestrationManager(t)
	lead := createChild(t, old, "", "Lead")
	near := createChild(t, old, lead.ID, "Near")
	far := &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far", Title: "Far"}
	// Without host links nothing is followed yet.
	openSwarm(t, old, lead.ID, map[string]SwarmWorker{near.ID: {Branch: "kaji/near"}, "Far": {Branch: "kaji/far", Remote: far}}, near.ID, "Far")

	// The daemon restarts while the worker's host is out of reach.
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(sp)
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	mgr.orch.remotePoll = time.Millisecond
	mgr.SetBranchFetcher(func(_ context.Context, c store.RemoteChild, branch string) (string, error) {
		return "FETCHED " + branch + " from " + c.HostName, nil
	})
	host := &farHost{}
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{}, errors.New("connected host is not online")
	})
	mgr.SetRemoteSessions(host)
	if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: near.ID, Text: "near work"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "retries", func() bool { return host.asked.Load() > 3 })
	waitDone(t, mgr, lead.ID, near.ID)
	if n := len(sp.requestsFor(lead.ID)); n != 0 {
		t.Fatalf("the lead was woken before all were done")
	}

	// It asks for permission, which the lead hears at once and only once.
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{TimedOut: true, Session: protocol.SessionSnapshot{ID: "se-far", Title: "Far", Status: protocol.SessionStatusRunning,
			PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm-1", ToolName: "Bash"}}}}, nil
	})
	waitFor(t, "the permission notice", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	asked := host.asked.Load()
	waitFor(t, "more answers", func() bool { return host.asked.Load() > asked+3 })
	waitSettled(t, mgr, lead.ID)
	reqs := sp.requestsFor(lead.ID)
	if len(reqs) != 1 || !strings.Contains(reqs[0].Prompt, `"sessionId": "kaji-far/se-far"`) {
		t.Fatalf("permission notices: %+v", reqs)
	}

	// Queued work keeps it going; then it is done.
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{LastMessage: "half", Session: protocol.SessionSnapshot{ID: "se-far", Status: protocol.SessionStatusIdle, QueuedMessages: []protocol.QueuedMessage{{ID: "q"}}}}, nil
	})
	asked = host.asked.Load()
	waitFor(t, "more answers", func() bool { return host.asked.Load() > asked+3 })
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{LastMessage: "far result", Session: protocol.SessionSnapshot{ID: "se-far", Status: protocol.SessionStatusIdle}}, nil
	})
	waitFor(t, "the results", func() bool { return len(sp.requestsFor(lead.ID)) == 2 })
	waitSettled(t, mgr, lead.ID)
	got := sp.requestsFor(lead.ID)[1].Prompt
	for _, want := range []string{"All 2 sessions", "done: near work", "branch kaji/near of your repository", "far result", "FETCHED kaji/far from far"} {
		if !strings.Contains(got, want) {
			t.Errorf("the message lacks %q: %s", want, got)
		}
	}
	if saved, err := st.ListFinishSubscriptions(); err != nil || len(saved) != 0 {
		t.Fatalf("subscriptions left: %+v %v", saved, err)
	}
	if saved, err := st.ListSwarms(); err != nil || len(saved) != 0 {
		t.Fatalf("swarms left: %+v %v", saved, err)
	}
}

func TestRemoteWorkerThatIsGoneEndsTheWait(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.orch.remotePoll = time.Millisecond
	host := &farHost{}
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{}, errors.New(`session "se-far" not found`)
	})
	mgr.SetRemoteSessions(host)
	lead := createChild(t, mgr, "", "Lead")
	openSwarm(t, mgr, lead.ID, map[string]SwarmWorker{"Far": {Branch: "b", Remote: &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far", Title: "Far"}}}, "Far")
	waitFor(t, "the notice", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	if got := sp.requestsFor(lead.ID)[0].Prompt; !strings.Contains(got, "was closed on far") {
		t.Fatalf("message: %s", got)
	}
}

func TestChildConfigStaysUnderTheCaller(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	lead, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Model: "large", Mode: protocol.SessionModeDefault}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := mgr.ChildConfig(lead.ID, protocol.SessionConfig{Mode: protocol.SessionModeFullAccess})
	if err != nil || cfg.Provider != "scripted" || cfg.Model != "large" || cfg.Mode != protocol.SessionModeDefault {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestQueuedSwarmTasksSurviveARestart(t *testing.T) {
	old, sp, st := newOrchestrationManager(t)
	lead := createChild(t, old, "", "Lead")
	worker := createChild(t, old, lead.ID, "Worker")
	sw, err := old.OpenSwarm(store.Swarm{CallerSessionID: lead.ID, BaseSHA: "abc", MaxWorkers: 3}, []store.SwarmTask{{Title: "a"}, {Title: "b"}, {Title: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	_, queued, _, _ := old.SwarmState(sw.ID)
	// The daemon stops with a's worker just created and b's worktree just made.
	old.editSwarmTask(queued[0].ID, func(s *store.FinishSubscription) bool { s.ChildSessionID, s.Branch = worker.ID, "x/a"; return true })
	old.PlaceSwarmTask(queued[1].ID, SwarmWorker{Branch: "x/b"})

	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(sp)
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	all := mgr.Swarms()
	if len(all) != 1 || all[0].BaseSHA != "abc" || all[0].MaxWorkers != 3 {
		t.Fatalf("swarms: %+v", all)
	}
	_, queued, running, _ := mgr.SwarmState(sw.ID)
	if len(running) != 1 || running[0].ChildSessionID != worker.ID || len(queued) != 2 || queued[0].Queued.Title != "b" || queued[0].Branch != "" || queued[1].Queued.Title != "c" {
		t.Fatalf("running %+v, queued %+v", running, queued)
	}

	// Canceled tasks are not started any more, a failed one is reported, and then the lead hears of all.
	if n := mgr.CancelSwarmTasks(queued[1:]); n != 1 || mgr.PlaceSwarmTask(queued[1].ID, SwarmWorker{}) {
		t.Fatalf("canceled %d tasks", n)
	}
	mgr.FailSwarmTask(queued[0], "no disk")
	if _, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: worker.ID, Text: "a's work"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the results", func() bool {
		reqs := sp.requestsFor(lead.ID)
		return len(reqs) > 0 && strings.Contains(reqs[len(reqs)-1].Prompt, "All 2 sessions")
	})
	if _, ok := mgr.SwarmOf(lead.ID); ok {
		t.Fatal("the swarm is still at work")
	}
	if err := mgr.AddSwarmTasks(sw.ID, []store.SwarmTask{{Title: "late"}}); !errors.Is(err, ErrNoSwarm) {
		t.Fatalf("added to a finished swarm: %v", err)
	}
}
