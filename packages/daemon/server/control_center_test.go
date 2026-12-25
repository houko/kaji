//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startMockDaemon(t *testing.T, home, addr string) *Daemon {
	t.Helper()
	mock := providers.NewMockProvider()
	mock.StepDelay = time.Millisecond
	d, err := Start(Options{HomeDir: home, ListenAddr: addr, Providers: []providers.Provider{mock}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func runTurn(t *testing.T, d *Daemon) string {
	t.Helper()
	snap, err := d.agents.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	return snap.ID
}

// The control center is the only daemon with a webhook, and the others report to it over its links.
func TestControlCenterMergesDaemons(t *testing.T) {
	grace := controlOfflineAfter
	controlOfflineAfter = 3 * time.Second
	defer func() { controlOfflineAfter = grace }()
	events := make(chan protocol.HookEvent, 500)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var ev protocol.HookEvent
		if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
			t.Error(err)
		}
		events <- ev
	}))
	t.Cleanup(hook.Close)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  webhook_url: "+hook.URL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	center := startMockDaemon(t, home, "127.0.0.1:0")
	homeA := t.TempDir()
	a, b := startMockDaemon(t, homeA, "127.0.0.1:0"), startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addrA, idA := a.Addr(), a.ServerID()

	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: center.WSURL()}, client.EventHandlers{})
	hosts := map[string]string{}
	for name, d := range map[string]*Daemon{"alpha": a, "beta": b} {
		h, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: name, URL: d.WSURL()})
		if err != nil {
			t.Fatal(err)
		}
		hosts[name] = h.ID
	}
	ready := func(name string) func() bool {
		return func() bool {
			center.control.mu.Lock()
			defer center.control.mu.Unlock()
			h := center.control.hosts[hosts[name]]
			return h != nil && h.cli != nil && h.ready
		}
	}
	waitFor(t, 15*time.Second, "both hosts to be watched", func() bool { return ready("alpha")() && ready("beta")() })

	var last int64
	next := func(what string, want func(protocol.HookEvent) bool) protocol.HookEvent {
		t.Helper()
		for {
			select {
			case ev := <-events:
				if ev.Sequence != last+1 {
					t.Fatalf("sequence %d after %d", ev.Sequence, last)
				}
				last = ev.Sequence
				if want(ev) {
					return ev
				}
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	// One agent on each daemon, and all three are heard of through the one webhook.
	want := map[string]string{runTurn(t, center): center.ServerID(), runTurn(t, a): idA, runTurn(t, b): b.ServerID()}
	for len(want) > 0 {
		ev := next("every agent to turn idle", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookAgentIdle })
		if want[ev.Agent.ID] != ev.ServerID || ev.HostName == "" {
			t.Fatalf("event %+v of agent %s, want server %s", ev, ev.Agent.ID, want[ev.Agent.ID])
		}
		delete(want, ev.Agent.ID)
	}
	st, err := cl.ControlStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Hosts) != 3 || st.Hosts[0].HostID != "" || st.Hosts[1].Name != "alpha" || st.Hosts[2].Name != "beta" {
		t.Fatalf("status = %+v", st)
	}
	for _, h := range st.Hosts {
		if !h.Online || h.Error != "" || len(h.Agents) != 1 || h.Agents[0].State != protocol.HookStateIdle {
			t.Fatalf("host = %+v, want one idle agent", h)
		}
	}

	// What happens while the link is down is caught up on, and too short an outage is not reported.
	for _, s := range a.connectedClientsSnapshot(nil, true).Sessions {
		if s.ViaHostLink {
			if _, err := a.disconnectClients(nil, protocol.DisconnectClientRequest{SessionID: s.SessionID}); err != nil {
				t.Fatal(err)
			}
		}
	}
	waitFor(t, 5*time.Second, "the link to drop", func() bool { return !ready("alpha")() })
	missed := runTurn(t, a)
	for _, typ := range []string{protocol.HookAgentStarted, protocol.HookAgentFinished, protocol.HookAgentIdle} {
		next(typ+" after the link dropped", func(ev protocol.HookEvent) bool {
			if ev.Type == protocol.HookHostOffline {
				t.Fatal("a short outage was reported")
			}
			return ev.Type == typ && ev.Agent.ID == missed
		})
	}

	a.Close()
	if ev := next("host.offline", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookHostOffline }); ev.ServerID != idA || ev.HostName != "alpha" {
		t.Fatalf("offline event = %+v", ev)
	}
	a = startMockDaemon(t, homeA, addrA)
	next("host.online", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookHostOnline && ev.ServerID == idA })
	waitFor(t, 15*time.Second, "alpha to be watched again", ready("alpha"))
	again := runTurn(t, a)
	next("an event of the restarted daemon", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookAgentIdle && ev.Agent.ID == again })
}

// A daemon that restarted has lost its event log, so the center reports what changed in its state.
func TestControlCenterReconcilesRestartedDaemon(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	got := make(chan protocol.HookEvent, 20)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var ev protocol.HookEvent
		_ = json.NewDecoder(r.Body).Decode(&ev)
		got <- ev
	}))
	defer hook.Close()
	if _, err := d.cfgMgr.SetConfigValue("control_center.webhook_url", hook.URL); err != nil {
		t.Fatal(err)
	}
	ag := func(id, state string) protocol.ControlAgent {
		return protocol.ControlAgent{HookAgent: protocol.HookAgent{ID: id}, State: state}
	}
	c, cli := d.control, &client.Client{}
	h := &controlHost{id: "h", serverID: "srv-h", name: "h", cli: cli, epoch: "one", seq: 9}
	h.setAgents([]protocol.ControlAgent{ag("done", "running"), ag("same", "running"), ag("gone", "idle")})
	c.watching(h, cli, protocol.ControlWatchResponse{Epoch: "two", Sequence: 2, Agents: []protocol.ControlAgent{ag("done", "idle"), ag("same", "running")}})
	// An event of the old run and one already in the state are left out.
	c.mu.Lock()
	for _, ce := range []protocol.ControlEvent{{Epoch: "one", Sequence: 10}, {Epoch: "two", Sequence: 2}, {Epoch: "two", Sequence: 3}} {
		ce.Event = protocol.HookEvent{ID: "x", ServerID: "forged", Type: protocol.HookAgentFailed, Agent: &protocol.HookAgent{ID: "same"}}
		c.applyLocked(h, ce)
	}
	c.mu.Unlock()
	for _, want := range []string{"agent.state done idle", "agent.idle done idle", "agent.state gone archived", "agent.failed same "} {
		select {
		case ev := <-got:
			if s := ev.Type + " " + ev.Agent.ID + " " + ev.State; s != want || ev.ServerID != "srv-h" {
				t.Fatalf("event %q of %s, want %q", s, ev.ServerID, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no event, want %q", want)
		}
	}
	if len(got) != 0 {
		t.Fatalf("unexpected event %+v", <-got)
	}
}
