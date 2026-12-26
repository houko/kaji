//go:build !js

package server

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// delegatingProvider ends its turn at once and leaves a subagent and a shell command running, until the test ends them through the reporter.
type delegatingProvider struct {
	*providers.MockProvider
	reporter chan providers.BackgroundReporter
}

func (p delegatingProvider) RunTurn(_ context.Context, req providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	req.Background.OnBackgroundWork([]providers.BackgroundWorkInput{{ID: "dev-server", Kind: protocol.BackgroundWorkKindShell}})
	req.Background.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "survey", Status: protocol.ProviderSubagentRunning, Background: true})
	p.reporter <- req.Background
	return providers.TurnResult{}, nil
}

func TestBackgroundSubagentKeepsTheDaemonBusy(t *testing.T) {
	prov := delegatingProvider{providers.NewMockProvider(), make(chan providers.BackgroundReporter, 1)}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{prov}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var mu sync.Mutex
	var pushed []bool
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
		var b protocol.DaemonBusy
		if sm.Type == protocol.MsgDaemonBusyChanged && json.Unmarshal(sm.Data, &b) == nil {
			mu.Lock()
			pushed = append(pushed, b.Busy)
			mu.Unlock()
		}
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Survey"}, Prompt: "Survey the workspace"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	reporter := <-prov.reporter
	waitFor("the turn to end", func() bool {
		snap, _ := d.sessions.Get(ag.ID)
		return snap.Status == protocol.SessionStatusIdle && snap.ActiveTurnID == ""
	})
	// The end of the turn reaches the listeners after the snapshot shows it.
	turnless := func() bool {
		d.gate.mu.Lock()
		defer d.gate.mu.Unlock()
		a, ok := d.gate.turns[ag.ID]
		return !ok || a.turnID == ""
	}
	waitFor("the gate to hear of the end of the turn", turnless)
	if b := d.daemonBusy(); !b.Busy || b.RunningTurns != 1 || len(b.Work) != 1 || b.Work[0].ID != ag.ID {
		t.Errorf("busy with a subagent running = %+v", b)
	}
	if n := d.awake.Leases(); n != 1 {
		t.Errorf("keep-awake leases with a subagent running = %d, want 1", n)
	}
	// Only the shell command is left, which holds nothing.
	reporter.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "survey", Status: protocol.ProviderSubagentCompleted})
	waitFor("the daemon to be idle", func() bool { return !d.daemonBusy().Busy && d.awake.Leases() == 0 })
	if snap, _ := d.sessions.Get(ag.ID); len(snap.BackgroundWork) != 1 {
		t.Fatalf("background work = %+v, want the shell command", snap.BackgroundWork)
	}
	waitFor("the push that says idle", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(pushed) > 0 && !pushed[len(pushed)-1]
	})
	mu.Lock()
	defer mu.Unlock()
	if slices.Index(pushed, false) != len(pushed)-1 {
		t.Fatalf("pushed busy states = %v, want idle only once the subagent ended", pushed)
	}
}

// The turn's end is announced after it was saved. A subagent that ends in between must not leave the daemon busy for good.
func TestSubagentEndingWithTheTurnLeavesTheDaemonIdle(t *testing.T) {
	prov := delegatingProvider{providers.NewMockProvider(), make(chan providers.BackgroundReporter, 1)}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{prov}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	settled := make(chan struct{})
	defer d.sessions.Subscribe("test", session.Listener{
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			if ev.Type == protocol.StreamTurnCompleted {
				(<-prov.reporter).OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "survey", Status: protocol.ProviderSubagentCompleted})
			}
		},
		OnTurnSettled: func(session.TurnSettled) { close(settled) },
	})()
	if _, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Survey"}, Prompt: "Survey the workspace"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-settled:
	case <-time.After(30 * time.Second):
		t.Fatal("the turn did not end")
	}
	if b := d.daemonBusy(); b.Busy {
		t.Errorf("busy with nothing running = %+v", b)
	}
	if n := d.awake.Leases(); n != 0 {
		t.Errorf("keep-awake leases with nothing running = %d, want 0", n)
	}
}

// Two changes at once must not leave the older state as the last one the clients hear of.
func TestLastPushedBusyStateIsTheCurrentOne(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{providers.NewMockProvider()}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for i := range 2000 {
		var wg sync.WaitGroup
		for _, working := range []bool{true, false} {
			wg.Go(func() {
				d.gate.mu.Lock()
				if working {
					d.gate.turns["se-1"] = busySession{title: "Survey", turnID: "turn-1"}
				} else {
					delete(d.gate.turns, "se-1")
				}
				d.gate.mu.Unlock()
				d.busyChanged()
			})
		}
		wg.Wait()
		now := keyOf(d.daemonBusy())
		d.gate.mu.Lock()
		pushed := d.gate.pushed
		d.gate.mu.Unlock()
		if pushed != now {
			t.Fatalf("round %d: last pushed %+v, but the daemon is %+v", i, pushed, now)
		}
	}
}
