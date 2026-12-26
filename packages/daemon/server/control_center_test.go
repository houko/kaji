//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// startControlCenter starts a daemon in the role whose webhook is the returned channel; events is YAML, or empty for the default ones.
func startControlCenter(t *testing.T, events string) (*Daemon, *client.Client, <-chan protocol.HookEvent) {
	t.Helper()
	got := make(chan protocol.HookEvent, 500)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var ev protocol.HookEvent
		if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
			t.Error(err)
		}
		got <- ev
	}))
	t.Cleanup(hook.Close)
	home := t.TempDir()
	cfg := "control_center:\n  enabled: true\n  webhook_url: " + hook.URL + "\n"
	if events != "" {
		cfg += "  events: " + events + "\n"
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	d := startMockDaemon(t, home, "127.0.0.1:0")
	return d, dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{}), got
}

// addControlHost links host to center and waits until its events are followed.
func addControlHost(t *testing.T, center *Daemon, cl *client.Client, name string, host *Daemon) (watched func() bool) {
	t.Helper()
	ch, err := cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: name, URL: host.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	watched = func() bool {
		center.control.mu.Lock()
		defer center.control.mu.Unlock()
		h := center.control.hosts[ch.ID]
		return h != nil && h.cli != nil && h.ready
	}
	waitFor(t, 15*time.Second, name+" to be watched", watched)
	return watched
}

func nextControlEvent(t *testing.T, events <-chan protocol.HookEvent, what string, want func(protocol.HookEvent) bool) protocol.HookEvent {
	t.Helper()
	timeout := time.After(60 * time.Second)
	for {
		select {
		case ev := <-events:
			if want(ev) {
				return ev
			}
		case <-timeout:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func runTurn(t *testing.T, d *Daemon, prompt string) string {
	t.Helper()
	snap, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	return snap.ID
}

// The control center is the only daemon with a webhook, and the others report to it over its links.
func TestControlCenterMergesDaemons(t *testing.T) {
	center, cl, events := startControlCenter(t, "[session.started, session.finished, session.idle, host.offline, host.online]")
	if _, err := center.cfgMgr.SetConfigValue("control_center.offline_after", "3s"); err != nil {
		t.Fatal(err)
	}
	homeA := t.TempDir()
	a, b := startMockDaemon(t, homeA, "127.0.0.1:0"), startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addrA, idA := a.Addr(), a.ServerID()
	alphaWatched := addControlHost(t, center, cl, "alpha", a)
	addControlHost(t, center, cl, "beta", b)

	var last int64
	next := func(what string, want func(protocol.HookEvent) bool) protocol.HookEvent {
		t.Helper()
		return nextControlEvent(t, events, what, func(ev protocol.HookEvent) bool {
			if ev.Sequence != last+1 {
				t.Fatalf("sequence %d after %d", ev.Sequence, last)
			}
			last = ev.Sequence
			return want(ev)
		})
	}
	// One session on each daemon, and all three are heard of through the one webhook.
	want := map[string]string{runTurn(t, center, "hello"): center.ServerID(), runTurn(t, a, "hello"): idA, runTurn(t, b, "hello"): b.ServerID()}
	for len(want) > 0 {
		ev := next("every session to turn idle", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookSessionIdle })
		if want[ev.Session.ID] != ev.ServerID || ev.HostName == "" {
			t.Fatalf("event %+v of session %s, want server %s", ev, ev.Session.ID, want[ev.Session.ID])
		}
		delete(want, ev.Session.ID)
	}
	st, err := cl.ControlStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Hosts) != 3 || st.Hosts[0].HostID != "" || st.Hosts[1].Name != "alpha" || st.Hosts[2].Name != "beta" {
		t.Fatalf("status = %+v", st)
	}
	for _, h := range st.Hosts {
		if !h.Online || h.Error != "" || len(h.Sessions) != 1 || h.Sessions[0].State != protocol.ControlStateDone {
			t.Fatalf("host = %+v, want one idle session", h)
		}
		if h.Load == nil || h.Placement == nil || h.Placement.Load == nil {
			t.Fatalf("%s is online with an empty load: %+v", h.Name, h)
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
	waitFor(t, 5*time.Second, "the link to drop", func() bool { return !alphaWatched() })
	missed := runTurn(t, a, "hello")
	for _, typ := range []string{protocol.HookSessionStarted, protocol.HookSessionFinished, protocol.HookSessionIdle} {
		next(typ+" after the link dropped", func(ev protocol.HookEvent) bool {
			if ev.Type == protocol.HookHostOffline {
				t.Fatal("a short outage was reported")
			}
			return ev.Type == typ && ev.Session.ID == missed
		})
	}

	a.Close()
	if ev := next("host.offline", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookHostOffline }); ev.ServerID != idA || ev.HostName != "alpha" {
		t.Fatalf("offline event = %+v", ev)
	}
	a = startMockDaemon(t, homeA, addrA)
	next("host.online", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookHostOnline && ev.ServerID == idA })
	waitFor(t, 15*time.Second, "alpha to be watched again", alphaWatched)
	again := runTurn(t, a, "hello")
	next("an event of the restarted daemon", func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookSessionIdle && ev.Session.ID == again
	})

	// Without the role the hosts are let go of.
	if _, err := center.cfgMgr.SetConfigValue("control_center.enabled", false); err != nil {
		t.Fatal(err)
	}
	center.control.tick(time.Now())
	if alphaWatched() {
		t.Error("a daemon without the role still follows its hosts")
	}
	if _, err := cl.ControlStatus(t.Context()); err == nil || !strings.Contains(err.Error(), "control_center.enabled") {
		t.Errorf("status without the role: %v", err)
	}
	if _, err := cl.RegisterControlTask(t.Context(), protocol.ControlTaskRegisterRequest{Key: "k", SessionID: again}); err == nil {
		t.Error("a daemon without the role registered a task")
	}
}

// A daemon that restarted has lost its event log, so the center reports what changed in its state.
func TestControlCenterReconcilesRestartedDaemon(t *testing.T) {
	d, _, got := startControlCenter(t, "[session.state, session.idle, session.failed, session.question]")
	se := func(id, state string) protocol.ControlSession {
		return protocol.ControlSession{HookSession: protocol.HookSession{ID: id}, State: state}
	}
	c, cli := d.control, &client.Client{}
	h := &controlHost{id: "h", serverID: "srv-h", name: "h", cli: cli, epoch: "one", seq: 9}
	h.setSessions([]protocol.ControlSession{se("done", "running"), se("same", "running"), se("gone", "idle")})
	c.watching(h, cli, protocol.ControlWatchResponse{Epoch: "two", Sequence: 2, Sessions: []protocol.ControlSession{se("done", "idle"), se("same", "running"), se("asks", "needs_input"), se("broke", "failed")}})
	// An event of the old run and one already in the state are left out, and so is one only the center may send.
	c.mu.Lock()
	for _, ce := range []protocol.ControlEvent{{Epoch: "one", Sequence: 10}, {Epoch: "two", Sequence: 2}, {Epoch: "two", Sequence: 3}} {
		ce.Event = protocol.HookEvent{ID: "x", ServerID: "forged", Type: protocol.HookSessionFailed, Session: &protocol.HookSession{ID: "same"}}
		c.applyLocked(h, ce)
	}
	c.applyLocked(h, protocol.ControlEvent{Epoch: "two", Sequence: 4, Event: protocol.HookEvent{Type: protocol.HookSessionQuestion, Session: &protocol.HookSession{ID: "same"}}})
	c.mu.Unlock()
	for _, want := range []string{"session.state done done", "session.idle done done", "session.state asks needs_input", "session.question asks needs_input", "session.state broke failed", "session.failed broke failed", "session.state gone archived", "session.failed same "} {
		select {
		case ev := <-got:
			if s := ev.Type + " " + ev.Session.ID + " " + ev.State; s != want || ev.ServerID != "srv-h" {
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

// The manager hears at once that a task needs an answer, and gets a digest of all tasks when it is due.
func TestControlCenterQuestionAndDigest(t *testing.T) {
	// Without the pressure of the machine the test runs on.
	center, cl, events := startControlCenter(t, "[session.idle, session.question]")
	if _, err := center.cfgMgr.SetConfigValue("control_center.needs_input_after", "off"); err != nil {
		t.Fatal(err)
	}
	host := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, cl, "alpha", host)
	id := runTurn(t, host, "hello")
	nextControlEvent(t, events, "the first turn", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookSessionIdle })
	eta := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	if _, err := cl.RegisterControlTask(t.Context(), protocol.ControlTaskRegisterRequest{Key: "PROJ-1", Title: "Ask", ETA: &eta, SessionID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := host.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "ask me a question"}); err != nil {
		t.Fatal(err)
	}
	ev := nextControlEvent(t, events, "the question", func(ev protocol.HookEvent) bool { return ev.Session != nil })
	if ev.Type != protocol.HookSessionQuestion || ev.Session.ID != id || ev.TaskKey != "PROJ-1" || ev.HostName != "alpha" {
		t.Fatalf("event = %+v, want the question of the task", ev)
	}

	check := func(d protocol.ControlDigest) {
		t.Helper()
		if len(d.Tasks) != 1 || len(d.Hosts) != 2 || d.Hosts[1].Sessions[protocol.HookStateNeedsInput] != 1 || len(d.NeedsInput) != 1 {
			t.Fatalf("digest = %+v", d)
		}
		if w := d.NeedsInput[0]; w.Session.ID != id || w.HostName != "alpha" || w.TaskKey != "PROJ-1" || w.Stuck || time.Since(w.Since) > time.Minute {
			t.Fatalf("waiting = %+v", w)
		}
		if task := d.Tasks[0]; task.State != protocol.HookStateNeedsInput || !task.Overdue || !task.ETA.Equal(eta) || task.HostName != "alpha" || task.Title != "Ask" {
			t.Fatalf("task = %+v", task)
		}
	}
	isDigest := func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookControlDigest }
	sequence := center.control.sender.Sequence
	now := time.Now()
	center.control.tick(now)
	before := sequence()
	center.control.tick(now.Add(59 * time.Minute))
	if sequence() != before {
		t.Fatal("the digest was sent before it was due")
	}
	center.control.tick(now.Add(time.Hour))
	check(*nextControlEvent(t, events, "the digest", isDigest).Digest)
	before = sequence()
	center.control.tick(now.Add(time.Hour + time.Second))
	if sequence() != before {
		t.Fatal("the digest was sent twice")
	}

	read, err := cl.ControlDigest(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	check(read)
	if sequence() != before {
		t.Fatal("reading the digest sent it")
	}
	if _, err := cl.ControlDigest(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	check(*nextControlEvent(t, events, "the requested digest", isDigest).Digest)

	if _, err := center.cfgMgr.SetConfigValue("control_center.digest_interval", "off"); err != nil {
		t.Fatal(err)
	}
	before = sequence()
	center.control.tick(now.Add(9 * time.Hour))
	if st, err := cl.ControlStatus(t.Context()); err != nil || st.NextDigest != nil || sequence() != before {
		t.Fatalf("with the digest off: next = %v, %v", st.NextDigest, err)
	}
}

func TestControlWebhookMissing(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	if _, err := d.cfgMgr.SetConfigValue("control_center.enabled", true); err != nil {
		t.Fatal(err)
	}
	cl := dialTestClient(t, context.Background(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if st, err := cl.ControlStatus(t.Context()); err != nil || st.Webhook || len(st.Hosts) != 1 {
		t.Errorf("status = %+v, %v", st, err)
	}
	if _, err := cl.ControlDigest(t.Context(), true); err == nil || !strings.Contains(err.Error(), "webhook_url") {
		t.Errorf("sending without a webhook: %v", err)
	}
}
