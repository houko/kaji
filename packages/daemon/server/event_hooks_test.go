//go:build !js

package server_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/resources"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startHookedDaemon starts a daemon whose control center posts to the returned channel.
func startHookedDaemon(t *testing.T, opts server.Options) (*server.Daemon, *client.Client, <-chan protocol.HookEvent) {
	t.Helper()
	events := make(chan protocol.HookEvent, 200)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var ev protocol.HookEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			t.Errorf("body %q: %v", body, err)
		}
		events <- ev
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  webhook_url: "+srv.URL+"/?token=hunter2\n  secret: hunter3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.HomeDir, opts.ListenAddr = home, "127.0.0.1:0"
	d, err := server.Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	return d, cl, events
}

// until collects the agent's events up to the first one that stop accepts.
func until(t *testing.T, events <-chan protocol.HookEvent, agentID string, stop func(protocol.HookEvent) bool) []protocol.HookEvent {
	t.Helper()
	var got []protocol.HookEvent
	timeout := time.After(60 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Agent == nil || ev.Agent.ID != agentID {
				continue
			}
			got = append(got, ev)
			if stop(ev) {
				return got
			}
		case <-timeout:
			t.Fatalf("timed out; events so far: %v", describe(got))
		}
	}
}

func describe(evs []protocol.HookEvent) []string {
	var out []string
	for _, ev := range evs {
		s := ev.Type
		switch {
		case ev.Turn != nil && ev.Turn.Outcome != "":
			s += ":" + ev.Turn.Outcome
		case ev.Type == protocol.HookAgentState:
			s += ":" + ev.State
		}
		out = append(out, s)
	}
	return out
}

func isIdle(ev protocol.HookEvent) bool { return ev.Type == protocol.HookAgentIdle }

func TestControlCenterReportsAgents(t *testing.T) {
	mock := providers.NewMockProvider()
	mock.StepDelay = 20 * time.Millisecond
	_, cl, events := startHookedDaemon(t, server.Options{Providers: []providers.Provider{mock}})
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	ag, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{Config: protocol.AgentConfig{Provider: "demo"}, Cwd: t.TempDir(), Prompt: "ask me a question"})
	if err != nil {
		t.Fatal(err)
	}
	asked := until(t, events, ag.ID, func(ev protocol.HookEvent) bool { return ev.State == protocol.HookStateNeedsInput })
	if !slices.Contains(describe(asked), "agent.started") {
		t.Fatalf("events before the question = %v, want agent.started", describe(asked))
	}
	// A queued message follows the first turn at once, so the agent is idle only after the second.
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "hello again"}); err != nil {
		t.Fatal(err)
	}
	snap, err := cl.GetAgent(ctx, ag.ID)
	if err != nil || len(snap.PendingQuestions) != 1 {
		t.Fatalf("agent = %+v, %v; want one question", snap, err)
	}
	if err := cl.AnswerQuestion(ctx, protocol.QuestionAnswerRequest{AgentID: ag.ID, QuestionID: snap.PendingQuestions[0].ID}); err != nil {
		t.Fatal(err)
	}
	rest := until(t, events, ag.ID, isIdle)
	want := []string{"agent.finished:completed", "agent.started", "agent.finished:completed", "agent.state:idle", "agent.idle"}
	got := slices.DeleteFunc(describe(rest), func(s string) bool { return s == "agent.state:running" || s == "agent.state:needs_input" })
	if !slices.Equal(got, want) {
		t.Fatalf("events after the answer = %v, want %v", got, want)
	}

	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "hit the usage limit"}); err != nil {
		t.Fatal(err)
	}
	failed := until(t, events, ag.ID, func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookAgentFailed })
	if last := failed[len(failed)-1]; last.Turn == nil || last.Turn.Error == "" {
		t.Fatalf("agent.failed = %+v, want the error", last)
	}
}

func TestControlCenterReportsHostPressure(t *testing.T) {
	th := resources.DefaultThresholds()
	// Any machine is short of memory by these, and none is past the severe threshold.
	th.MemoryEnter, th.MemoryExit, th.MemorySevere = 2, 3, 0
	th.DiskEnter, th.DiskSevere, th.LoadEnter, th.LoadSevere = 0, 0, 1e9, 1e9
	_, cl, events := startHookedDaemon(t, server.Options{ResourceSampleInterval: 20 * time.Millisecond, ResourceThresholds: &th})
	next := func() protocol.HookEvent {
		t.Helper()
		select {
		case ev := <-events:
			return ev
		case <-time.After(30 * time.Second):
			t.Fatal("no event")
			return protocol.HookEvent{}
		}
	}
	ev := next()
	if ev.Type != protocol.HookHostPressure || ev.Load == nil || ev.Load.Level != protocol.PressureWarning || ev.Load.Pressure == nil || ev.Load.Pressure.Kind != protocol.PressureMemory || ev.Load.Machine.Cores == 0 {
		t.Fatalf("event = %+v", ev)
	}
	time.Sleep(200 * time.Millisecond) // several more samples with the same pressure
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.HostPressureWarnings = false
	// Saving the settings from a client, which does not see the webhook, must keep it.
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if ev = next(); ev.Type != protocol.HookHostPressure || ev.Load.Level != protocol.PressureNone || ev.Load.Pressure != nil || ev.Sequence != 2 {
		t.Fatalf("event = %+v, want only the end of the pressure", ev)
	}
}

// A restart takes running turns up again, so closing the daemon must not report them as ended.
func TestControlCenterSilentOnClose(t *testing.T) {
	mock := providers.NewMockProvider()
	mock.StepDelay = time.Millisecond
	d, cl, events := startHookedDaemon(t, server.Options{Providers: []providers.Provider{mock}})
	ag, err := cl.CreateAgent(t.Context(), protocol.CreateAgentRequest{Config: protocol.AgentConfig{Provider: "demo"}, Cwd: t.TempDir(), Prompt: "hang forever"})
	if err != nil {
		t.Fatal(err)
	}
	until(t, events, ag.ID, func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookAgentStarted })
	d.Close()
	for len(events) > 0 {
		if ev := <-events; ev.Type != protocol.HookAgentState || ev.State != protocol.HookStateRunning {
			t.Fatalf("event after close = %+v", ev)
		}
	}
}

func TestControlCenterHiddenFromClients(t *testing.T) {
	_, cl, _ := startHookedDaemon(t, server.Options{})
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(cfg); strings.Contains(string(b), "hunter") || cfg.ControlCenter.WebhookURL != "" {
		t.Fatalf("a client sees the webhook: %s", b)
	}
}
