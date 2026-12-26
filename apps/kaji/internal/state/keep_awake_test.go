package state

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// nextKeepAwakeSet waits for the next keep-awake set the client sends.
func (d *fakeConfigDaemon) nextKeepAwakeSet(t *testing.T) configSaveReq {
	t.Helper()
	select {
	case req := <-d.keepAwakeSets:
		return req
	case <-time.After(5 * time.Second):
		t.Fatal("no keep-awake set arrived")
		return configSaveReq{}
	}
}

// replyKeepAwake answers a keep-awake set with the status the daemon reports, or with an error when err is not empty.
func (d *fakeConfigDaemon) replyKeepAwake(req configSaveReq, st protocol.KeepAwakeStatus, err string) {
	sm := protocol.SessionMessage{Type: protocol.MsgKeepAwakeSetResp, RequestID: req.id}
	if err != "" {
		sm.Type, sm.Error = protocol.MsgRPCError, err
	} else {
		sm.Data, _ = json.Marshal(st)
	}
	payload, _ := json.Marshal(sm)
	d.send(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
}

// The selector skips a choice equal to the mode it shows, so the chosen mode has to show before the daemon answers: picking Off and then While sessions run again would otherwise leave the daemon on Off.
func TestKeepAwakeChoiceShowsBeforeTheDaemonAnswers(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{})
	h.s.Lifecycle.KeepAwake.Set(protocol.KeepAwakeStatus{Mode: protocol.KeepAwakeSession, Supported: true})

	h.s.SetKeepAwakeMode(protocol.KeepAwakeOff)
	if got := h.s.Lifecycle.KeepAwake.GetUntracked().Mode; got != protocol.KeepAwakeOff {
		t.Fatalf("mode shown right after choosing Off = %q, want off", got)
	}
	first := h.daemon.nextKeepAwakeSet(t)
	h.s.SetKeepAwakeMode(protocol.KeepAwakeSession)
	second := h.daemon.nextKeepAwakeSet(t)
	if first.cfg.KeepAwake != protocol.KeepAwakeOff || second.cfg.KeepAwake != protocol.KeepAwakeSession {
		t.Fatalf("sets sent = %q then %q, want off then session", first.cfg.KeepAwake, second.cfg.KeepAwake)
	}

	h.daemon.replyKeepAwake(first, protocol.KeepAwakeStatus{Mode: protocol.KeepAwakeOff, Supported: true}, "")
	h.runPost(t)
	h.daemon.replyKeepAwake(second, protocol.KeepAwakeStatus{Mode: protocol.KeepAwakeSession, Supported: true}, "")
	h.runPost(t)
	if got := h.s.Lifecycle.KeepAwake.GetUntracked().Mode; got != protocol.KeepAwakeSession {
		t.Fatalf("mode shown after both replies = %q, want session", got)
	}
}

func TestKeepAwakeChoiceTheDaemonRejectsIsUndone(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{})
	h.s.Lifecycle.KeepAwake.Set(protocol.KeepAwakeStatus{Mode: protocol.KeepAwakeSession, Supported: true})

	h.s.SetKeepAwakeMode(protocol.KeepAwakeOn)
	h.daemon.replyKeepAwake(h.daemon.nextKeepAwakeSet(t), protocol.KeepAwakeStatus{}, "no sleep assertion")
	h.runPost(t)
	if got := h.s.Lifecycle.KeepAwake.GetUntracked().Mode; got != protocol.KeepAwakeSession {
		t.Fatalf("mode shown after the daemon rejected On = %q, want session", got)
	}
}

func TestKeepAwakeChoiceLeavesTheNextHostAlone(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{})
	h.s.Lifecycle.KeepAwake.Set(protocol.KeepAwakeStatus{Mode: protocol.KeepAwakeSession, Supported: true})

	h.s.SetKeepAwakeMode(protocol.KeepAwakeOn)
	set := h.daemon.nextKeepAwakeSet(t)
	h.s.client = nil
	h.s.ActiveHostID.Set("remote")
	h.s.Lifecycle.KeepAwake.Set(protocol.KeepAwakeStatus{Mode: protocol.KeepAwakeOff, Supported: true})
	h.daemon.replyKeepAwake(set, protocol.KeepAwakeStatus{}, "no sleep assertion")
	h.runPost(t)
	if got := h.s.Lifecycle.KeepAwake.GetUntracked().Mode; got != protocol.KeepAwakeOff {
		t.Fatalf("mode shown for the new host = %q, want its own", got)
	}
}

func TestQuitCountsSessionsWithSubagentsAtWork(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{})
	h.s.Lifecycle.Mode = core.NewSignal(h.s.Scope, string(localdaemon.ModeManaged))
	h.s.Sessions = core.NewSignalFunc(h.s.Scope, []protocol.SessionSnapshot{
		{ID: "turn", Status: protocol.SessionStatusRunning},
		{ID: "subagent", Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "s", Status: protocol.ProviderSubagentRunning, Background: true}}},
		{ID: "subagent done", Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "s", Status: protocol.ProviderSubagentCompleted, Background: true}}},
		{ID: "dismissed", Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "s", Status: protocol.ProviderSubagentRunning, Dismissed: true}}},
		{ID: "command", Status: protocol.SessionStatusIdle, BackgroundWork: []protocol.BackgroundWorkItem{{ID: "b", Kind: protocol.BackgroundWorkKindShell}}},
		{ID: "archived", Status: protocol.SessionStatusRunning, Archived: true},
	}, nil)
	if n := h.s.SessionsStoppedByQuit(); n != 2 {
		t.Fatalf("SessionsStoppedByQuit = %d, want the running turn and the session whose subagent runs", n)
	}
}
