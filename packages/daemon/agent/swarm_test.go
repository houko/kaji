//go:build !js

package agent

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

func TestSwarmCollectsRemoteWorkerAcrossRestart(t *testing.T) {
	old, sp, st := newOrchestrationManager(t)
	lead := createChild(t, old, "", "Lead")
	near := createChild(t, old, lead.ID, "Near")
	far := &store.RemoteChild{ServerID: "kaji-far", HostName: "far", AgentID: "ag-far", Title: "Far"}
	if err := old.OpenSwarm(lead.ID, []SwarmWorker{{AgentID: near.ID, Branch: "kaji/near"}, {AgentID: "ag-far", Branch: "kaji/far", Remote: far}}); err != nil {
		t.Fatal(err)
	}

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
	mgr.SetRemoteAgents(host)
	if _, err := mgr.Deliver(protocol.SendAgentMessageRequest{AgentID: near.ID, Text: "near work"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "retries", func() bool { return host.asked.Load() > 3 })
	waitDone(t, mgr, lead.ID, near.ID)
	if n := len(sp.requestsFor(lead.ID)); n != 0 {
		t.Fatalf("the lead was woken before all were done")
	}

	// It asks for permission, which the lead hears at once and only once.
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{TimedOut: true, Agent: protocol.AgentSnapshot{ID: "ag-far", Title: "Far", Status: protocol.AgentStatusRunning,
			PendingPermissions: []protocol.AgentPermissionRequest{{ID: "perm-1", ToolName: "Bash"}}}}, nil
	})
	waitFor(t, "the permission notice", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	asked := host.asked.Load()
	waitFor(t, "more answers", func() bool { return host.asked.Load() > asked+3 })
	waitSettled(t, mgr, lead.ID)
	reqs := sp.requestsFor(lead.ID)
	if len(reqs) != 1 || !strings.Contains(reqs[0].Prompt, `"agentId": "kaji-far/ag-far"`) {
		t.Fatalf("permission notices: %+v", reqs)
	}

	// Queued work keeps it going; then it is done.
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{LastMessage: "half", Agent: protocol.AgentSnapshot{ID: "ag-far", Status: protocol.AgentStatusIdle, QueuedMessages: []protocol.QueuedMessage{{ID: "q"}}}}, nil
	})
	asked = host.asked.Load()
	waitFor(t, "more answers", func() bool { return host.asked.Load() > asked+3 })
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{LastMessage: "far result", Agent: protocol.AgentSnapshot{ID: "ag-far", Status: protocol.AgentStatusIdle}}, nil
	})
	waitFor(t, "the results", func() bool { return len(sp.requestsFor(lead.ID)) == 2 })
	waitSettled(t, mgr, lead.ID)
	got := sp.requestsFor(lead.ID)[1].Prompt
	for _, want := range []string{"All 2 agents", "done: near work", "branch kaji/near of your repository", "far result", "FETCHED kaji/far from far"} {
		if !strings.Contains(got, want) {
			t.Errorf("the message lacks %q: %s", want, got)
		}
	}
	if saved, err := st.ListFinishSubscriptions(); err != nil || len(saved) != 0 {
		t.Fatalf("subscriptions left: %+v %v", saved, err)
	}
}

func TestRemoteWorkerThatIsGoneEndsTheWait(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	mgr.orch.remotePoll = time.Millisecond
	host := &farHost{}
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{}, errors.New(`agent "ag-far" not found`)
	})
	mgr.SetRemoteAgents(host)
	lead := createChild(t, mgr, "", "Lead")
	if err := mgr.OpenSwarm(lead.ID, []SwarmWorker{{AgentID: "ag-far", Branch: "b", Remote: &store.RemoteChild{ServerID: "kaji-far", HostName: "far", AgentID: "ag-far", Title: "Far"}}}); err != nil {
		t.Fatal(err)
	}
	mgr.FollowSwarm(lead.ID)
	waitFor(t, "the notice", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	if got := sp.requestsFor(lead.ID)[0].Prompt; !strings.Contains(got, "was closed on far") {
		t.Fatalf("message: %s", got)
	}
}

func TestChildConfigStaysUnderTheCaller(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	lead, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "scripted", Model: "large", Mode: protocol.AgentModeDefault}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := mgr.ChildConfig(lead.ID, protocol.AgentConfig{Mode: protocol.AgentModeFullAccess})
	if err != nil || cfg.Provider != "scripted" || cfg.Model != "large" || cfg.Mode != protocol.AgentModeDefault {
		t.Fatalf("%+v %v", cfg, err)
	}
}
