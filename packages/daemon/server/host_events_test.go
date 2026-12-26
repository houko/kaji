//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// hostBench is a control center whose own state the test changes and checks at the times it chooses.
type hostBench struct {
	*filterBench
	now time.Time
}

func newHostBench(t *testing.T, events string) *hostBench {
	t.Helper()
	b := &hostBench{newFilterBench(t, events), time.Now()}
	b.d.hostEvents.close()
	b.sent = b.c.sender.Sequence()
	for len(b.got) > 0 {
		<-b.got
	}
	return b
}

func (b *hostBench) after(d time.Duration) {
	b.now = b.now.Add(d)
	b.d.hostEvents.check(b.t.Context(), b.now)
}

func sessionRef(id string) *protocol.HookSession {
	return &protocol.HookSession{ID: id, Provider: "demo"}
}

func TestProvidersAreReportedOnceTheyStayChanged(t *testing.T) {
	b := newHostBench(t, "[host.provider_lost, host.provider_ready]")
	f := b.d.hostEvents
	set := func(ready bool) {
		f.mu.Lock()
		f.state.Providers["demo"] = ready
		f.mu.Unlock()
	}
	set(false)
	b.after(0)
	b.after(30 * time.Second)
	b.want("ready for a moment")
	b.after(31 * time.Second)
	if ev := b.want("ready", "host.provider_ready")[0]; !ev.Provider.Ready || ev.Provider.ID != "demo" || !strings.Contains(ev.Summary, "Kaji Demo Agent can be used now") {
		t.Errorf("event = %+v", ev)
	}
	b.after(time.Hour)
	b.want("still ready")

	// The registry has no agent that breaks, so a profile of a program that does not exist stands for one.
	if _, err := b.d.cfgMgr.SetConfigValue("providers.gone", map[string]any{"extends": "claude", "command": []any{filepath.Join(t.TempDir(), "none")}, "label": "Gone"}); err != nil {
		t.Fatal(err)
	}
	b.d.replaceProviders()
	f.mu.Lock()
	f.state.Providers["gone"] = true
	f.mu.Unlock()
	b.after(time.Second)
	b.after(2 * time.Minute)
	if ev := b.want("lost", "host.provider_lost")[0]; ev.Provider.ID != "gone" || ev.Provider.Ready {
		t.Errorf("event = %+v", ev)
	}
}

func TestConfigErrorsAreReported(t *testing.T) {
	b := newHostBench(t, "[daemon.config_error, daemon.config_fixed]")
	path := filepath.Join(b.d.cfgMgr.HomeDir(), "config.yaml")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b.after(time.Minute)
	b.want("a good one")
	if err := os.WriteFile(path, append(slices.Clone(good), "\narchive_finished_after: soon\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	b.now = time.Now()
	b.after(time.Second)
	b.want("just written")
	b.after(time.Minute)
	if ev := b.want("an error", "daemon.config_error")[0]; !strings.Contains(ev.Daemon.Error, "archive_finished_after") {
		t.Errorf("event = %+v", ev.Daemon)
	}
	if got := b.d.hostEvents.details(t.Context()).ConfigError; got == "" {
		t.Error("the details have no error")
	}
	b.after(time.Hour)
	b.want("the same error")
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	b.after(time.Hour)
	b.want("fixed", "daemon.config_fixed")
}

func TestAccessThatEndsIsReported(t *testing.T) {
	b := newHostBench(t, "[auth.expiring, auth.expired]")
	add := func(id string, lasts time.Duration) {
		end := b.now.Add(lasts)
		if err := b.d.store.CreatePrincipal(protocol.AccessPrincipal{ID: id, Name: id, CreatedAt: b.now, ExpiresAt: &end}, "secret-"+id); err != nil {
			t.Fatal(err)
		}
	}
	add("phone", 30*24*time.Hour)
	b.after(time.Minute)
	b.want("long before the end")
	b.after(27 * 24 * time.Hour)
	if ev := b.want("soon", "auth.expiring")[0]; ev.Auth.ID != "phone" || ev.Auth.ExpiresAt == nil || !strings.Contains(ev.Summary, "phone") {
		t.Errorf("event = %+v", ev)
	}
	b.after(24 * time.Hour)
	b.want("said already")
	b.after(3 * 24 * time.Hour)
	b.want("ended", "auth.expired")
	add("short", 8*time.Hour)
	b.after(5 * time.Hour)
	b.want("a short access")
	b.after(2 * time.Hour)
	b.want("its last quarter", "auth.expiring")

	b.d.pulls.mu.Lock()
	b.d.pulls.token = "t"
	b.d.pulls.mu.Unlock()
	b.d.pulls.refused()
	b.after(time.Second)
	if ev := b.want("GitHub refuses", "auth.expired")[0]; ev.Auth.Kind != protocol.AuthGitHub || ev.Auth.Error == "" {
		t.Errorf("event = %+v", ev.Auth)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGitHubSaysWhenTheTokenEnds(t *testing.T) {
	was := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = was })
	header := ""
	http.DefaultTransport = roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Github-Authentication-Token-Expiration": {header}}, Body: http.NoBody}, nil
	})
	want := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, h := range []string{"2027-01-02 03:04:05 UTC", "2027-01-02 05:04:05 +0200", ""} {
		header = h
		p := &pullRequestEvents{}
		req, _ := http.NewRequest(http.MethodGet, "https://api.github.com/", nil)
		if _, err := (expiryReader{p}).RoundTrip(req); err != nil {
			t.Fatal(err)
		}
		if got, _ := p.signIn(); h != "" && !got.Equal(want) || h == "" && !got.IsZero() {
			t.Errorf("%q ends at %v", h, got)
		}
	}
}

func TestSwarmEventsAreReported(t *testing.T) {
	b := newHostBench(t, "[swarm.worker_spawned, swarm.worker_finished, swarm.budget_hit, placement.queued]")
	sub := store.FinishSubscription{ID: "t1", GroupID: "sw", CallerSessionID: "lead", Queued: &store.SwarmTask{Title: "Fix it"}}
	note := func(kind protocol.SwarmEventKind, detail string) { b.d.sessions.NoteSwarmTask(sub, kind, detail) }
	note(protocol.SwarmTaskQueued, "It waits for a worker.")
	b.want("queued")
	note(protocol.SwarmTaskWaiting, "No host has room.")
	if ev := b.want("no room", "placement.queued")[0]; !slices.Equal(ev.Placement.Reasons, []string{"No host has room"}) || ev.Swarm.TaskID != "t1" {
		t.Errorf("event = %+v", ev.Placement)
	}
	sub.ID = "t2"
	note(protocol.SwarmTaskWaiting, "No host has room.")
	b.want("the same reason for another task")

	sub.Task, sub.Queued, sub.ChildSessionID = sub.Queued, nil, "worker"
	note(protocol.SwarmTaskStarted, "It got a worker.")
	if ev := b.want("a worker", "swarm.worker_spawned")[0]; ev.Swarm.WorkerSessionID != "worker" || ev.Swarm.LeadSessionID != "lead" {
		t.Errorf("event = %+v", ev.Swarm)
	}
	note(protocol.SwarmTaskFailed, "Its worker failed: no key.")
	if ev := b.want("its end", "swarm.worker_finished")[0]; ev.Swarm.Outcome != protocol.SwarmTaskFailed || !strings.Contains(ev.Summary, "no key") {
		t.Errorf("event = %q %+v", ev.Summary, ev.Swarm)
	}
	b.d.hostEvents.swarmEvent(protocol.SwarmEvent{SwarmID: "sw"}, &protocol.TurnLimit{StopID: "s", Kind: protocol.LimitSwarmCost, Measure: protocol.LimitMeasureUSD, Limit: 5, Used: 5})
	if ev := b.want("the budget", "swarm.budget_hit")[0]; ev.Swarm.Budget.Limit != 5 {
		t.Errorf("event = %+v", ev.Swarm)
	}
}

func TestSelfUpdateIsReportedOncePerVersion(t *testing.T) {
	b := newHostBench(t, "[daemon.update_started, daemon.update_failed]")
	step := func(state, latest, detail string) {
		b.d.AutoUpdateChanged(protocol.AutoUpdateStatus{State: state, Latest: latest, Detail: detail})
	}
	step(protocol.AutoUpdateError, "9.0.0", "no network")
	b.want("the release could not be looked up")
	for range 3 {
		step(protocol.AutoUpdateInstalling, "9.0.0", "")
		step(protocol.AutoUpdateError, "9.0.0", "the signature is wrong")
	}
	if ev := b.want("a download that fails", "daemon.update_started", "daemon.update_failed")[1]; ev.Daemon.NextVersion != "9.0.0" || ev.Daemon.Error != "the signature is wrong" {
		t.Errorf("event = %+v", ev.Daemon)
	}
	step(protocol.AutoUpdateInstalling, "9.0.1", "")
	b.want("the next version", "daemon.update_started")
}

// What was reported before a restart is not reported again.
func TestCloudBudgetIsReportedOncePerStepAndDay(t *testing.T) {
	url, events := hookReceiver(t)
	home := t.TempDir()
	cfg := "control_center:\n  enabled: true\n  webhook_url: " + url + "\n  events: [cloud.budget]\ncloud:\n  aws:\n    daily_budget_usd: 10\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	first := startMockDaemon(t, home, "127.0.0.1:0")
	// Its own check could otherwise see the first rate without its end.
	first.hostEvents.close()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	if err := first.store.SetCloudRate("n", "aws", today, 8.5); err != nil {
		t.Fatal(err)
	}
	if err := first.store.SetCloudRate("n", "aws", today.Add(time.Hour), 0); err != nil {
		t.Fatal(err)
	}
	first.Close()
	for range 2 {
		d := startMockDaemon(t, home, "127.0.0.1:0")
		d.hostEvents.check(t.Context(), time.Now())
		d.Close()
	}
	ev := nextControlEvent(t, events, "the budget", func(protocol.HookEvent) bool { return true })
	if ev.Cloud == nil || ev.Cloud.Percent != 80 || ev.Cloud.Provider != "aws" || ev.Budget == nil || ev.Budget.SpentUSD != 8.5 {
		t.Errorf("event = %+v", ev)
	}
	if len(events) > 0 {
		t.Errorf("reported again: %+v", <-events)
	}
}

func TestPlacementIsReported(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 4)
	url, events := hookReceiver(t)
	for key, value := range map[string]any{"control_center.webhook_url": url, "control_center.events": []string{"placement.queued", "placement.dispatched", "placement.failed"}, "control_center.enabled": true} {
		if _, err := here.cfgMgr.SetConfigValue(key, value); err != nil {
			t.Fatal(err)
		}
	}
	here.cpu.Store(99)
	there.cpu.Store(99)
	waitFor(t, 60*time.Second, "both hosts to be busy", func() bool {
		here.conn.placer.Refresh(ctx)
		return !slices.ContainsFunc(here.conn.placer.Status(ctx).Hosts, func(h protocol.PlacementHost) bool { return h.Reason == "" })
	})
	created := make(chan error, 1)
	go func() {
		_, err := here.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: here.repo, CreateWorktree: true, Placement: &protocol.PlacementRequest{}, InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Sort the list"}, InitialPrompt: "hello"})
		created <- err
	}()
	queued := nextControlEvent(t, events, "the wait", func(protocol.HookEvent) bool { return true })
	if queued.Type != protocol.HookPlacementQueued || len(queued.Placement.Reasons) != 2 || queued.Placement.Title != "Sort the list" || len(created) > 0 {
		t.Fatalf("event = %+v %+v", queued, queued.Placement)
	}
	if q := here.hostEvents.details(ctx).Queue; len(q) != 1 || q[0].Title != "Sort the list" {
		t.Errorf("queue = %+v", q)
	}
	there.cpu.Store(1)
	sent := nextControlEvent(t, events, "the host", func(protocol.HookEvent) bool { return true })
	if p := sent.Placement; sent.Type != protocol.HookPlacementDispatched || p.ChosenHost == "" || p.Why == "" || p.SessionID == "" || p.WorkspaceID == "" {
		t.Errorf("event = %+v %+v", sent, sent.Placement)
	}
	if q := here.hostEvents.details(ctx).Queue; len(q) != 0 {
		t.Errorf("queue = %+v", q)
	}
	// The event is sent before the answer, which the end of the test would cancel.
	if err := <-created; err != nil {
		t.Error(err)
	}
}

// Everything about a session that the center can tell from its state is told once, whatever the host sends.
func TestControlCenterReportsTheLifeOfASession(t *testing.T) {
	b := newFilterBench(t, "[session.created, session.phase, session.progress, session.permission_requested, session.question, session.idle, session.archived]")
	now := time.Now().UTC()
	report := func(typ, state, phase, activity string) {
		p := &protocol.SessionProgress{Phase: phase, Activity: activity, ReportedAt: &now}
		b.host(protocol.HookEvent{Type: typ, Time: time.Now(), Session: sessionRef("a"), State: state, Progress: p})
	}
	b.state("a", protocol.HookStateRunning, nil)
	b.want("new", "session.created a")
	report(protocol.HookSessionProgress, protocol.HookStateRunning, "implementing", "one")
	b.want("the first phase", "session.phase a")
	report(protocol.HookSessionProgress, protocol.HookStateRunning, "implementing", "two")
	report(protocol.HookSessionProgress, protocol.HookStateRunning, "implementing", "three")
	b.want("too soon")
	due := func(at time.Time) {
		b.c.mu.Lock()
		defer b.c.mu.Unlock()
		b.c.progressDueLocked(b.h, at)
	}
	due(time.Now().Add(time.Minute))
	b.want("still too soon")
	due(time.Now().Add(6 * time.Minute))
	if ev := b.want("the newest progress", "session.progress a")[0]; ev.Progress.Activity != "three" {
		t.Errorf("progress = %+v", ev.Progress)
	}
	due(time.Now().Add(time.Hour))
	b.want("nothing new")
	report(protocol.HookSessionProgress, protocol.HookStateRunning, "testing", "four")
	if ev := b.want("another phase", "session.phase a")[0]; ev.PreviousPhase != "implementing" || !strings.Contains(ev.Summary, "testing, before implementing") {
		t.Errorf("event = %+v", ev)
	}

	need := func(id, kind string) protocol.ControlNeed {
		return protocol.ControlNeed{RequestID: id, SessionNeed: protocol.SessionNeed{Kind: kind, Text: "Bash: make ship", Since: now.Add(-time.Hour)}}
	}
	asks := func(typ string, needs ...protocol.ControlNeed) {
		b.host(protocol.HookEvent{Type: typ, Session: sessionRef("a"), State: protocol.HookStateNeedsInput, NeedsInputSince: &needs[0].Since, Needs: needs})
	}
	asks(protocol.HookSessionState, need("p", protocol.NeedApproval))
	asks(protocol.HookSessionPermission, need("p", protocol.NeedApproval))
	if ev := b.want("a permission", "session.permission_requested a")[0]; ev.Needs[0].AgeSeconds < 3600 || !strings.Contains(ev.Summary, "make ship") {
		t.Errorf("event = %q %+v", ev.Summary, ev.Needs)
	}
	if n := b.c.status(t.Context()).NeedsInput; len(n) != 1 || len(n[0].Needs) != 1 || n[0].Needs[0].RequestID != "p" {
		t.Errorf("status = %+v", n)
	}
	b.state("a", protocol.HookStateRunning, nil)
	asks(protocol.HookSessionState, need("q", protocol.NeedDecision))
	b.want("a question", "session.question a")
	b.state("a", protocol.HookStateArchived, nil)
	b.state("a", protocol.HookStateArchived, nil)
	b.want("gone", "session.archived a")
	b.host(protocol.HookEvent{Type: protocol.HookSessionCreated, Session: sessionRef("b")})
	b.want("what the center derives itself")
}

// What changed while a host was away is told as if it had been heard.
func TestControlCenterReportsTheLifeOfASessionMeanwhile(t *testing.T) {
	b := newFilterBench(t, "[session.created, session.phase, session.progress, session.permission_requested, session.question, session.idle, session.archived]")
	in := func(id, state, phase string, requests ...protocol.ControlNeed) protocol.ControlSession {
		s := protocol.ControlSession{HookSession: *sessionRef(id), State: state, Requests: requests}
		if phase != "" {
			s.Progress = &protocol.SessionProgress{Phase: phase}
		}
		if len(requests) > 0 {
			s.NeedsInputSince = &requests[0].Since
		}
		return s
	}
	back := func(sessions ...protocol.ControlSession) {
		b.c.mu.Lock()
		defer b.c.mu.Unlock()
		b.c.reconcileLocked(b.h, protocol.ControlWatchResponse{Sessions: sessions})
	}
	ask := func(id string) protocol.ControlNeed {
		return protocol.ControlNeed{RequestID: id, SessionNeed: protocol.SessionNeed{Kind: protocol.NeedApproval, Text: "Bash: make ship", Since: time.Now().UTC()}}
	}
	back(in("a", protocol.HookStateRunning, "implementing"))
	b.want("new", "session.created a")
	back(in("a", protocol.HookStateRunning, "implementing"))
	b.want("nothing new")
	back(in("a", protocol.HookStateRunning, "testing"))
	b.want("another phase", "session.phase a")
	first := ask("p")
	back(in("a", protocol.HookStateNeedsInput, "testing", first))
	b.want("a permission", "session.permission_requested a")
	back(in("a", protocol.HookStateNeedsInput, "testing", first))
	b.want("the same permission")
	back(in("a", protocol.HookStateNeedsInput, "testing", ask("q")))
	b.want("another permission", "session.permission_requested a")
	back(in("a", protocol.HookStateDone, "testing"))
	b.want("done", "session.idle a")
	back()
	b.want("gone", "session.archived a")
}

func TestControlCenterPassesOnHostEvents(t *testing.T) {
	b := newFilterBench(t, "")
	b.want("nothing happened")
	for _, typ := range protocol.FleetEventTypes {
		b.host(protocol.HookEvent{Type: typ})
		b.want(typ + " without its payload")
		ev := sampleEvent(typ, time.Now())
		ev.HostName = "forged"
		b.host(ev)
		if got := b.want(typ, typ)[0]; got.HostName != "alpha" || got.ServerID != "srv-h" {
			t.Errorf("%s is from %s", typ, got.HostName)
		}
	}
}

// One request answers for all hosts, and an offline one with what it said last.
func TestControlStatusHasTheDetailsOfEveryHost(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	host := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, cl, "alpha", host)
	check := func(what string, hosts int, details func(int) *protocol.HostDetails) {
		t.Helper()
		if hosts != 2 {
			t.Fatalf("%s: %d hosts", what, hosts)
		}
		for i := range hosts {
			if d := details(i); d == nil || !slices.ContainsFunc(d.Providers, func(p protocol.HookProvider) bool { return p.ID == "demo" && p.Ready }) {
				t.Errorf("%s: host %d has %+v", what, i, d)
			}
		}
	}
	st, err := cl.ControlStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	check("status", len(st.Hosts), func(i int) *protocol.HostDetails { return st.Hosts[i].Details })
	host.Close()
	digest, err := cl.ControlDigest(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	check("digest", len(digest.Hosts), func(i int) *protocol.HostDetails { return digest.Hosts[i].Details })
}

// The event webhook of a daemon has the same events, without a control center.
func TestEventWebhookReportsTheLifeOfASession(t *testing.T) {
	url, events := hookReceiver(t)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("event_webhook:\n  url: "+url+"\n  events: [session.created, session.permission_requested, session.phase, session.archived]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mock := providers.NewMockProvider()
	mock.StepDelay = time.Millisecond
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{mock}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	next := func(typ string) protocol.HookEvent {
		t.Helper()
		ev := nextControlEvent(t, events, typ, func(protocol.HookEvent) bool { return true })
		if ev.Type != typ || ev.Summary == "" {
			b, _ := json.Marshal(ev)
			t.Fatalf("got %s, want %s", b, typ)
		}
		return ev
	}
	id := runTurn(t, d, "hello")
	next(protocol.HookSessionCreated)
	if err := cl.Call(t.Context(), protocol.MsgSessionProgressReportReq, protocol.SessionProgressReport{SessionID: id, Phase: protocol.PhaseTesting}, nil); err != nil {
		t.Fatal(err)
	}
	next(protocol.HookSessionPhase)
	if err := d.sessions.Delete(id); err != nil {
		t.Fatal(err)
	}
	next(protocol.HookSessionArchived)
}
