//go:build !js

package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/repowatch"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// saveCutSession leaves a session in home as a daemon does that was killed in the middle of its turn.
func saveCutSession(t *testing.T, home string) {
	t.Helper()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-cut", Title: "Cut", Cwd: t.TempDir(), Provider: "demo", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-cut", TurnStartedAt: new(time.Now().Add(-time.Minute).UTC()), QueuedMessages: []protocol.QueuedMessage{{ID: "q-1", Text: "and then this"}}}); err != nil {
		t.Fatal(err)
	}
}

// A daemon that was killed says so of the prompt it was at, once it is back.
func TestEventWebhookReportsACutPrompt(t *testing.T) {
	url, events := hookReceiver(t)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("event_webhook:\n  url: "+url+"\n  events: [session.prompt_cut]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	saveCutSession(t, home)
	d := startMockDaemon(t, home, "127.0.0.1:0")
	ev := nextControlEvent(t, events, "the cut prompt", func(protocol.HookEvent) bool { return true })
	if ev.Type != protocol.HookSessionPromptCut || ev.Session == nil || ev.Session.ID != "se-cut" || ev.Cut == nil || ev.Cut.Queued != 1 || time.Since(ev.Cut.At) > time.Minute {
		t.Fatalf("event = %+v", ev)
	}
	if want := `"Cut" (se-cut): a restart of the daemon cut its prompt off. Behind it wait 1 prompt. It goes on when somebody writes to it.`; ev.Summary != want {
		t.Errorf("summary = %q", ev.Summary)
	}

	cut := func() *protocol.HookPromptCut {
		d.eventHooks.mu.Lock()
		defer d.eventHooks.mu.Unlock()
		return d.eventHooks.sessions["se-cut"].Cut
	}
	if cut() == nil {
		t.Fatal("a control center that connects later does not hear of it")
	}
	if _, err := d.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: "se-cut", Text: "go on"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the session to go on", func() bool { return cut() == nil })
	d.Close()
	startMockDaemon(t, home, "127.0.0.1:0")
	time.Sleep(300 * time.Millisecond)
	if len(events) != 0 {
		t.Fatalf("a restart that cut nothing: %+v", <-events)
	}
}

// A center that was killed says so of its own session too, also when it had not written that one down yet.
func TestControlCenterReportsACutPromptAfterACrash(t *testing.T) {
	url, events := hookReceiver(t)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  enabled: true\n  webhook_url: "+url+"\n  events: [session.prompt_cut]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	saveCutSession(t, home)
	d := startMockDaemon(t, home, "127.0.0.1:0")
	c := d.control
	for range 2 {
		c.mu.Lock()
		c.resumeLocalLocked(time.Now().Add(controlResumeAfter))
		c.mu.Unlock()
	}
	if ev := nextControlEvent(t, events, "the cut prompt", func(protocol.HookEvent) bool { return true }); ev.Type != protocol.HookSessionPromptCut || ev.Session.ID != "se-cut" || ev.Cut.Queued != 1 {
		t.Fatalf("event = %+v", ev)
	}
	if n := c.sender.Sequence(); n != 1 {
		t.Errorf("%d events, want one", n)
	}
}

// The center hears of a host's restart by its new state, whether that differs from the last known one or not.
func TestControlCenterReportsACutPrompt(t *testing.T) {
	b := newFilterBench(t, "[session.failed, session.question, session.prompt_cut]")
	cut := &protocol.HookPromptCut{At: time.Now().UTC(), Queued: 2}
	se := func(id, state string, cut *protocol.HookPromptCut) protocol.ControlSession {
		return protocol.ControlSession{HookSession: protocol.HookSession{ID: id}, State: state, Cut: cut}
	}
	restart := func(epoch string, list ...protocol.ControlSession) {
		b.c.watching(b.h, b.h.cli, protocol.ControlWatchResponse{Epoch: epoch, Sessions: list})
	}
	b.h.setSessions([]protocol.ControlSession{se("ran", "running", nil), se("waited", "waiting_input", nil), se("broke", "running", nil), se("fine", "running", nil)})
	list := []protocol.ControlSession{se("ran", "waiting_input", cut), se("waited", "waiting_input", cut), se("broke", "failed", cut), se("fine", "running", nil)}
	restart("two", list...)
	evs := b.want("a restart", "session.prompt_cut ran", "session.prompt_cut waited", "session.prompt_cut broke")
	if ev := evs[0]; ev.Cut.Queued != 2 || ev.HostName != "alpha" || ev.State != protocol.HookStateWaitingInput {
		t.Errorf("event = %+v", ev)
	}
	b.check(time.Now().Add(time.Minute))
	b.want("no question about the same stop")

	// The host sends no such event itself, so one from a link is left out.
	b.host(protocol.HookEvent{Type: protocol.HookSessionPromptCut, Session: &protocol.HookSession{ID: "fine"}, Cut: cut})
	b.want("an event of a link")
	restart("two again", list...)
	b.want("the same cut again")
	again := &protocol.HookPromptCut{At: cut.At.Add(time.Hour)}
	restart("three", se("ran", "waiting_input", again), list[1], list[2], list[3])
	b.want("the next one", "session.prompt_cut ran")
}

func TestControlCenterReportsItsOwnCutPrompts(t *testing.T) {
	b := newFilterBench(t, "[session.idle, session.prompt_cut]")
	cut := &protocol.HookPromptCut{At: time.Now().UTC()}
	se := func(id, state string, cut *protocol.HookPromptCut) protocol.ControlSession {
		return protocol.ControlSession{HookSession: protocol.HookSession{ID: id}, State: state, Cut: cut}
	}
	now := []protocol.ControlSession{se("ran", "waiting_input", cut), se("waited", "waiting_input", cut), se("known", "waiting_input", cut), se("resumed", "running", nil), se("new", "waiting_input", cut)}
	c := b.c
	c.mu.Lock()
	c.local.setSessions(now)
	c.resume = map[string]protocol.ControlSession{"ran": se("ran", "running", nil), "waited": se("waited", "waiting_input", nil), "known": now[2], "resumed": se("resumed", "running", nil)}
	c.atStart = map[string]protocol.ControlSession{}
	for _, s := range now {
		c.atStart[s.ID] = s
	}
	c.resumeLocalLocked(time.Now().Add(time.Hour))
	kept := c.local.sessions["ran"].Cut
	c.mu.Unlock()
	got := map[string]int{}
	for c.sender.Sequence() > b.sent {
		b.sent++
		ev := <-b.got
		got[ev.Type+" "+ev.Session.ID]++
	}
	if len(got) != 3 || got["session.prompt_cut new"] != 1 || got["session.prompt_cut ran"] != 1 || got["session.prompt_cut waited"] != 1 || kept == nil {
		t.Errorf("events = %v, kept %v", got, kept)
	}
}

// What the watcher read last counts, also when the host of the session knew it differently.
func TestQueryKnowsConflictsAndTheBaseBranch(t *testing.T) {
	now := time.Now()
	const url = "https://github.com/acme/app/pull/7"
	known := repowatch.Known{Mergeable: new(false), Behind: true, ReadAt: now}
	known.State = "open"
	k := knownPulls{byURL: map[string]repowatch.Known{url: known}}
	r := protocol.ControlSessionReport{PullRequests: []protocol.ControlSessionPullRequest{{Number: 7, URL: url, State: "open", CheckedAt: new(now.Add(-time.Minute))}}}
	k.fill(&r)
	if p := r.PullRequests[0]; !p.Conflict || !p.BehindBase {
		t.Errorf("pull request = %+v", p)
	}
	if news := sessionsNews([]protocol.ControlSessionReport{r}); !news[0].PullRequests[0].Conflict {
		t.Error("a new conflict makes no digest worth sending")
	}
	known.Mergeable, known.Behind, known.ReadAt = new(true), false, now.Add(time.Minute)
	k.byURL[url] = known
	k.fill(&r)
	if p := r.PullRequests[0]; p.Conflict || p.BehindBase {
		t.Errorf("solved: %+v", p)
	}
}
