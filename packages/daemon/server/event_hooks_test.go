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

// startHookedDaemon starts a daemon whose event webhook is the returned channel.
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
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("event_webhook:\n  url: "+srv.URL+"/?token=hunter2\n  secret: hunter3\n"), 0o600); err != nil {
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

// until collects the session's events up to the first one that stop accepts.
func until(t *testing.T, events <-chan protocol.HookEvent, sessionID string, stop func(protocol.HookEvent) bool) []protocol.HookEvent {
	t.Helper()
	var got []protocol.HookEvent
	timeout := time.After(60 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Session == nil || ev.Session.ID != sessionID {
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
		case ev.Type == protocol.HookSessionState:
			s += ":" + ev.State
		}
		out = append(out, s)
	}
	return out
}

func isIdle(ev protocol.HookEvent) bool { return ev.Type == protocol.HookSessionIdle }

func TestEventWebhookReportsSessions(t *testing.T) {
	mock := providers.NewMockProvider()
	mock.StepDelay = 20 * time.Millisecond
	_, cl, events := startHookedDaemon(t, server.Options{Providers: []providers.Provider{mock}})
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "demo"}, Cwd: t.TempDir(), Prompt: "ask me a question"})
	if err != nil {
		t.Fatal(err)
	}
	asked := until(t, events, ag.ID, func(ev protocol.HookEvent) bool { return ev.State == protocol.HookStateNeedsInput })
	if !slices.Contains(describe(asked), "session.started") {
		t.Fatalf("events before the question = %v, want session.started", describe(asked))
	}
	// A queued message follows the first turn at once, so the session is idle only after the second.
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hello again"}); err != nil {
		t.Fatal(err)
	}
	snap, err := cl.GetSession(ctx, ag.ID)
	if err != nil || len(snap.PendingQuestions) != 1 {
		t.Fatalf("session = %+v, %v; want one question", snap, err)
	}
	if err := cl.AnswerQuestion(ctx, protocol.QuestionAnswerRequest{SessionID: ag.ID, QuestionID: snap.PendingQuestions[0].ID}); err != nil {
		t.Fatal(err)
	}
	rest := until(t, events, ag.ID, isIdle)
	want := []string{"session.finished:completed", "session.started", "session.finished:completed", "session.state:done", "session.idle"}
	got := slices.DeleteFunc(describe(rest), func(s string) bool {
		return s == "session.state:running" || s == "session.state:needs_input" || s == "session.progress"
	})
	if !slices.Equal(got, want) {
		t.Fatalf("events after the answer = %v, want %v", got, want)
	}
	// The to-do list of the session is progress that it need not report.
	if !slices.ContainsFunc(rest, func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookSessionProgress && ev.Progress != nil && ev.Progress.Todo != nil && ev.Progress.Todo.Total == 2
	}) {
		t.Errorf("no progress of the to-do list in %v", describe(rest))
	}

	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hit the usage limit"}); err != nil {
		t.Fatal(err)
	}
	failed := until(t, events, ag.ID, func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookSessionFailed })
	if last := failed[len(failed)-1]; last.Turn == nil || last.Turn.Error == "" {
		t.Fatalf("session.failed = %+v, want the error", last)
	}
}

// A session that compacts its context after its last turn is done only after that, so the end of the turn is reported twice.
func TestEventWebhookReportsATurnAgainAfterItsCompaction(t *testing.T) {
	mock := providers.NewMockProvider()
	mock.StepDelay = 20 * time.Millisecond
	_, cl, events := startHookedDaemon(t, server.Options{Providers: []providers.Provider{mock}})
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "demo"}, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SetSessionAutoCompact(ctx, protocol.SessionAutoCompactSetRequest{SessionID: ag.ID, Setting: &protocol.AutoCompactSetting{Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "fill context with the whole repository"}); err != nil {
		t.Fatal(err)
	}
	var ends []protocol.HookTurn
	for _, ev := range until(t, events, ag.ID, isIdle) {
		if ev.Type == protocol.HookSessionFinished {
			ends = append(ends, *ev.Turn)
		}
	}
	if len(ends) != 2 || !ends[0].Continues || ends[1].Continues || ends[0].ID == "" || ends[0].ID != ends[1].ID || ends[1].Outcome != protocol.HookTurnCompleted {
		t.Fatalf("the turn ended as %+v, want it once with a compaction to follow and once as the last", ends)
	}
}

func TestEventWebhookReportsHostPressure(t *testing.T) {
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
	if ev.Type != protocol.HookHostPressure || ev.Host == nil || ev.Host.Level != protocol.PressureWarning || ev.Host.Pressure == nil || ev.Host.Pressure.Kind != protocol.PressureMemory || ev.Host.Machine.Cores == 0 {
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
	if ev = next(); ev.Type != protocol.HookHostPressure || ev.Host.Level != protocol.PressureNone || ev.Host.Pressure != nil || ev.Sequence != 2 {
		t.Fatalf("event = %+v, want only the end of the pressure", ev)
	}
}

// A restart takes running turns up again, so closing the daemon must not report them as ended.
func TestEventWebhookSilentOnClose(t *testing.T) {
	mock := providers.NewMockProvider()
	mock.StepDelay = time.Millisecond
	d, cl, events := startHookedDaemon(t, server.Options{Providers: []providers.Provider{mock}})
	ag, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "demo"}, Cwd: t.TempDir(), Prompt: "hang forever"})
	if err != nil {
		t.Fatal(err)
	}
	until(t, events, ag.ID, func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookSessionStarted })
	d.Close()
	for len(events) > 0 {
		// The to-do list of the running turn may have moved on just before.
		if ev := <-events; ev.Type != protocol.HookSessionState && ev.Type != protocol.HookSessionProgress || ev.State != protocol.HookStateRunning {
			t.Fatalf("event after close = %+v", ev)
		}
	}
}

func TestEventWebhookHiddenFromClients(t *testing.T) {
	_, cl, _ := startHookedDaemon(t, server.Options{})
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(cfg); strings.Contains(string(b), "hunter") || cfg.EventWebhook.URL != "" {
		t.Fatalf("a client sees the webhook: %s", b)
	}
}

func TestClientEditsKeepTheRolloutTargetAndCloudBudgets(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("rollout:\n  target: r2\n  r2:\n    bucket: builds\ncloud:\n  gcp:\n    daily_budget_usd: 12.5\n    images: {base: kaji-base}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "target: r2") || !strings.Contains(string(data), "bucket: builds") || !strings.Contains(string(data), "daily_budget_usd: 12.5") || !strings.Contains(string(data), "base: kaji-base") {
		t.Fatalf("config.yaml: %s, %v", data, err)
	}
	st, err := cl.CloudStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range st.Providers {
		want := float64(protocol.DefaultCloudDailyBudgetUSD)
		if p.ID == "gcp" {
			want = 12.5
		}
		if p.Budget == nil || p.Budget.DailyUSD != want {
			t.Errorf("budget of %s = %+v, want %v", p.ID, p.Budget, want)
		}
	}
}
