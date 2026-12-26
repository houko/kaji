//go:build !js

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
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
	b := newRolloutBench(t)
	b.host(protocol.HookEvent{Type: protocol.HookRolloutDone})
	b.run("", "", 0)
	b.want("without a rollout")
	b.host(protocol.HookEvent{Type: protocol.HookRolloutFailed, Time: b.now, Rollout: &protocol.HookRollout{Commit: "abc"}})
	b.run("", "", 0)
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

	// One that a start took up again and that is done like before was told of when it ended.
	c.mu.Lock()
	c.local.setSessions([]protocol.ControlSession{se("again", "done")})
	c.resume = map[string]protocol.ControlSession{"again": se("again", "running")}
	c.atStart = map[string]protocol.ControlSession{"again": se("again", "done")}
	c.mu.Unlock()
	for _, state := range []string{"running", "done"} {
		c.localEvent(protocol.HookEvent{Type: protocol.HookSessionState, Session: &protocol.HookSession{ID: "again"}, State: state})
	}
	c.localEvent(protocol.HookEvent{Type: protocol.HookSessionIdle, Session: &protocol.HookSession{ID: "again"}, State: "done"})
	c.mu.Lock()
	c.resumeLocalLocked(now.Add(time.Hour))
	c.mu.Unlock()
	b.want("the end of one that went on", "session.idle again")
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
		payload := map[string]bool{"session": ev.Session != nil, "pr": ev.PullRequest != nil && ev.PullRequest.Number == 1, "rollout": ev.Rollout != nil, "release": ev.Rollout != nil, "host": true, "control": true, "swarm": ev.Swarm != nil, "placement": ev.Placement != nil, "cloud": ev.Cloud != nil, "daemon": ev.Daemon != nil, "auth": ev.Auth != nil}
		if kind, _, _ := strings.Cut(typ, "."); !payload[kind] {
			b, _ := json.Marshal(ev)
			t.Errorf("%s has no payload: %s", typ, b)
		}
		if ev.Summary == "" || ev.Summary == typ || strings.ContainsAny(ev.Summary, "\n") || !strings.HasSuffix(ev.Summary, ".") {
			t.Errorf("%s says %q", typ, ev.Summary)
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
