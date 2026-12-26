//go:build !js

package server

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/daemon/rollout"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (b *filterBench) disk(level string) {
	host := &protocol.HookHost{Level: level}
	if level != protocol.PressureNone {
		host.Pressure = &protocol.HostPressure{Kind: protocol.PressureDisk, Severity: level}
	}
	b.host(protocol.HookEvent{Type: protocol.HookHostPressure, Host: host})
}

// A full disk does not pass by itself, so it is reported without pressure_after and from the level warning on.
func TestControlCenterReportsALowDiskAtOnce(t *testing.T) {
	b := newFilterBench(t, "[host.pressure]")
	start := time.Now()
	b.disk(protocol.PressureWarning)
	b.want("a low disk", "host.pressure warning")
	b.disk(protocol.PressureWarning)
	b.check(start.Add(time.Hour))
	b.want("the same")
	b.disk(protocol.PressureSevere)
	b.want("it got worse", "host.pressure severe")
	b.disk(protocol.PressureWarning)
	b.want("between the levels")
	b.disk(protocol.PressureNone)
	b.want("just over")
	b.check(time.Now().Add(6 * time.Minute))
	b.want("over for long", "host.pressure none")
	b.disk(protocol.PressureWarning)
	b.want("the next time", "host.pressure warning")
}

func TestControlCenterPassesOnRollouts(t *testing.T) {
	b := newFilterBench(t, "")
	b.host(protocol.HookEvent{Type: protocol.HookRolloutDone})
	b.want("without a rollout")
	b.host(protocol.HookEvent{Type: protocol.HookRolloutFailed, Rollout: &protocol.HookRollout{Commit: "abc"}})
	if ev := b.want("a rollout of a host", "rollout.failed")[0]; ev.Rollout.Commit != "abc" || ev.HostName != "alpha" {
		t.Errorf("event = %+v", ev)
	}
}

// What happens on a host while the center restarts, which a rollout does to it, is pushed afterwards, and nothing twice.
func TestControlCenterCatchesUpAfterItsRestart(t *testing.T) {
	url, events := hookReceiver(t)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  enabled: true\n  webhook_url: "+url+"\n  events: [session.idle]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	center := startMockDaemon(t, home, "127.0.0.1:0")
	host := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, dialTestClient(t, t.Context(), client.Options{URL: center.WSURL()}, client.EventHandlers{}), "alpha", host)
	isIdle := func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookSessionIdle }
	before := runTurn(t, host, "hello")
	if ev := nextControlEvent(t, events, "the first session", isIdle); ev.Session.ID != before {
		t.Fatalf("event = %+v", ev)
	}
	center.Close()
	missed := runTurn(t, host, "hello")
	waitFor(t, 30*time.Second, "the turn to end while the center is down", func() bool {
		host.eventHooks.mu.Lock()
		defer host.eventHooks.mu.Unlock()
		return host.eventHooks.sessions[missed].State == protocol.HookStateDone
	})
	startMockDaemon(t, home, "127.0.0.1:0")
	if ev := nextControlEvent(t, events, "the session that ended meanwhile", isIdle); ev.Session.ID != missed || ev.HostName != "alpha" {
		t.Fatalf("event = %+v, want session %s", ev, missed)
	}
}

// The sessions of the center itself are compared once they had the time to be taken up again.
func TestControlCenterComparesItsOwnSessions(t *testing.T) {
	b := newFilterBench(t, "[session.idle, session.question]")
	se := func(id, state string) protocol.ControlSession {
		return protocol.ControlSession{HookSession: protocol.HookSession{ID: id}, State: state}
	}
	c, now := b.c, time.Now()
	c.mu.Lock()
	c.local.setSessions([]protocol.ControlSession{se("ended", "done"), se("goes-on", "running"), se("same", "done")})
	c.resume = map[string]protocol.ControlSession{"ended": se("ended", "running"), "goes-on": se("goes-on", "running"), "same": se("same", "done"), "gone": se("gone", "running")}
	c.atStart = map[string]protocol.ControlSession{"ended": se("ended", "done"), "goes-on": se("goes-on", "done"), "same": se("same", "done")}
	c.resumeAt = now.Add(time.Second)
	c.resumeLocalLocked(now)
	c.mu.Unlock()
	b.want("too early")
	c.mu.Lock()
	c.resumeLocalLocked(now.Add(time.Second))
	c.resumeLocalLocked(now.Add(time.Minute))
	c.mu.Unlock()
	b.want("the one that ended", "session.idle ended")
}

// The end of a rollout is published once, also when it replaced the daemon, and one from before the first watch is not.
func TestRolloutEvents(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "rollouts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	begin := time.Now().UTC()
	tick := begin
	write := func(commit, phase, why string, started time.Time) {
		t.Helper()
		ro := &rollout.Rollout{Commit: commit, Version: "1.2.3.4", Phase: phase, Error: why, StartedAt: started, Nodes: []rollout.NodeState{{ID: "local", Name: "this computer", Result: rollout.Result{Outcome: rollout.Rolled, Version: "1.2.3.4"}}}}
		if phase == rollout.PhaseDone || phase == rollout.PhaseFailed {
			ro.FinishedAt = &tick
		}
		file := filepath.Join(dir, "state.json")
		if err := devrelease.WriteJSON(file, rollout.State{Rollout: ro}); err != nil {
			t.Fatal(err)
		}
		tick = tick.Add(time.Second)
		if err := os.Chtimes(file, tick, tick); err != nil {
			t.Fatal(err)
		}
	}
	got := make(chan protocol.HookEvent, 10)
	var stop func()
	start := func() {
		stop = watchRollouts(slog.New(slog.DiscardHandler), home, 5*time.Millisecond, func(ev protocol.HookEvent) { got <- ev })
	}
	quiet := func(what string) {
		t.Helper()
		time.Sleep(60 * time.Millisecond)
		if len(got) != 0 {
			t.Fatalf("%s: event %+v", what, <-got)
		}
	}
	want := func(typ, commit string) protocol.HookEvent {
		t.Helper()
		select {
		case ev := <-got:
			if ev.Type != typ || ev.Rollout.Commit != commit || ev.Rollout.Version != "1.2.3.4" || len(ev.Rollout.Nodes) != 1 || ev.Rollout.Nodes[0].Name != "this computer" || ev.Rollout.Nodes[0].Outcome != "rolled" {
				t.Fatalf("event = %+v, want %s of %s", ev, typ, commit)
			}
			return ev
		case <-time.After(10 * time.Second):
			t.Fatalf("no %s of %s", typ, commit)
			return protocol.HookEvent{}
		}
	}
	write("a", rollout.PhaseDone, "", begin)
	start()
	quiet("a rollout from before")
	write("b", rollout.PhaseRolling, "", begin.Add(time.Minute))
	quiet("a rollout that runs")
	// The rollout replaces the daemon and ends while it is down.
	stop()
	write("b", rollout.PhaseDone, "", begin.Add(time.Minute))
	start()
	want(protocol.HookRolloutDone, "b")
	write("b", rollout.PhaseWaiting, "", begin.Add(time.Minute))
	write("b", rollout.PhaseDone, "", begin.Add(time.Minute))
	quiet("done again after a check of the nodes")
	stop()
	start()
	quiet("a restart")
	write("c", rollout.PhaseFailed, strings.Repeat("x", 5000)+"the cause", begin.Add(2*time.Minute))
	if ev := want(protocol.HookRolloutFailed, "c"); !strings.HasSuffix(ev.Rollout.Error, "the cause") || len(ev.Rollout.Error) > maxRolloutError+10 {
		t.Errorf("error of %d bytes", len(ev.Rollout.Error))
	}
	stop()
}

// A turn that ends has the repository read at once, long before the interval is over.
func TestPullRequestIsPushedWhenTheTurnEnds(t *testing.T) {
	isolateGit(t)
	gh := githubtest.New(t)
	url, events := hookReceiver(t)
	h := startOnGitHub(t, gh, t.TempDir(), "control_center:\n  enabled: true\n  webhook_url: "+url+"\n  events: [pr.opened]\n")
	h.signIn(t, t.Context(), gh)
	id := sessionOn(t, h.cl, "feat/x")
	waitFor(t, 30*time.Second, "the first read", func() bool {
		r := h.pulls.watcher.Repositories()
		return len(r) == 1 && r[0].ReadAt != nil
	})
	// From here on only the end of a turn can cause a read.
	h.pulls.watcher.SetInterval(time.Hour)
	h.pulls.sync(t.Context())
	time.Sleep(200 * time.Millisecond)
	gh.SetPull(appPull(7, "feat/x", "open"))
	begin := time.Now()
	if _, err := h.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	ev := nextControlEvent(t, events, "the pull request", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookPROpened })
	if took := time.Since(begin); ev.PullRequest.Number != 7 || ev.Session == nil || ev.Session.ID != id || took > 20*time.Second {
		t.Errorf("event = %+v after %s", ev, took)
	}
}

func TestControlWebhookTest(t *testing.T) {
	d, cl, events := startControlCenter(t, "[session.idle]")
	for _, typ := range protocol.ControlTestTypes {
		res, err := cl.TestControlWebhook(t.Context(), typ)
		if err != nil || res.Status != 200 || res.Error != "" || res.LeftOut != (typ != protocol.HookSessionIdle && typ != protocol.HookSessionStuck && typ != protocol.HookControlTest) {
			t.Fatalf("%s: %+v, %v", typ, res, err)
		}
		ev := nextControlEvent(t, events, typ, func(ev protocol.HookEvent) bool { return ev.Test })
		if ev.Type != typ || ev.ID != res.Event.ID || ev.ServerID != d.ServerID() || ev.HostName == "" {
			t.Errorf("%s: received %+v", typ, ev)
		}
		payload := map[string]bool{"session": ev.Session != nil, "pr": ev.PullRequest != nil && ev.PullRequest.Number == 1, "rollout": ev.Rollout != nil, "worktree": ev.Cleanup != nil, "host": typ != protocol.HookHostGC || ev.GC != nil, "control": true}
		if kind, _, _ := strings.Cut(typ, "."); !payload[kind] {
			b, _ := json.Marshal(ev)
			t.Errorf("%s has no payload: %s", typ, b)
		}
	}
	if _, err := cl.TestControlWebhook(t.Context(), "pr.exploded"); err == nil {
		t.Error("an unknown type was sent")
	}
	if _, err := d.cfgMgr.SetConfigValue("control_center.webhook_url", "http://127.0.0.1:1/?token=hunter2"); err != nil {
		t.Fatal(err)
	}
	if res, err := cl.TestControlWebhook(t.Context(), ""); err != nil || res.Error == "" || res.Status != 0 || strings.Contains(res.Error, "hunter2") {
		t.Errorf("an unreachable receiver: %+v, %v", res, err)
	}
}

// A session that came to a stop needs somebody too, but not one that its daemon is taking up again, nor one without a message yet.
func TestControlCenterReportsStoppedSessions(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	later := func(d time.Duration) {
		b.c.mu.Lock()
		defer b.c.mu.Unlock()
		b.c.stoppedLocked(b.h, time.Now().Add(d))
	}
	b.state("new", protocol.HookStateWaitingInput, nil)
	b.state("a", protocol.HookStateRunning, nil)
	b.state("a", protocol.HookStateWaitingInput, nil)
	later(time.Second)
	b.want("at first")
	b.state("a", protocol.HookStateRunning, nil)
	later(time.Minute)
	b.want("taken up again")
	b.state("a", protocol.HookStateWaitingInput, nil)
	later(time.Minute)
	if ev := b.want("stopped", "session.question a")[0]; ev.State != protocol.HookStateWaitingInput {
		t.Errorf("event = %+v", ev)
	}
	later(time.Hour)
	b.want("reported once")
}
