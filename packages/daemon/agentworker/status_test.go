//go:build unix && !ios && !android

package agentworker_test

import (
	"encoding/json"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Clients see an agent's worker, follow what it does, and find it again behind the next daemon.
func TestClientsFollowTheWorkerOfAnSession(t *testing.T) {
	f := newFixture(t)
	updates := make(chan protocol.AgentWorkerStatus, 64)
	watch := func() {
		cl := client.New(client.Options{URL: f.d.WSURL()}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
			var st protocol.AgentWorkerStatus
			if sm.Type == protocol.MsgAgentWorkerEvent && json.Unmarshal(sm.Data, &st) == nil {
				updates <- st
			}
		}})
		if err := cl.Connect(f.ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cl.Close() })
	}
	heard := func(what string, ok func(*protocol.AgentWorker) bool) {
		t.Helper()
		for {
			select {
			case st := <-updates:
				if ok(st.Worker) {
					return
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("clients did not hear of %s", what)
			}
		}
	}
	running := func(w *protocol.AgentWorker) bool { return w != nil && w.State == protocol.WorkerRunning }
	isIdle := func(w *protocol.AgentWorker) bool { return w != nil && w.State == protocol.WorkerIdle }
	get := func(id string) *protocol.AgentWorker {
		t.Helper()
		st, err := f.cl.AgentWorker(f.ctx, id)
		if err != nil || st.SessionID != id || st.Worker == nil {
			t.Fatalf("worker %+v, %v", st, err)
		}
		return st.Worker
	}

	watch()
	id := f.session("steps")
	f.awaitLines(id, 3)
	heard("the turn", running)
	w := get(id)
	turn := f.await(id, "the turn", func(a protocol.SessionSnapshot) bool { return a.ActiveTurnID != "" }).ActiveTurnID
	if w.PID != f.workers()[0] || w.Version != server.Version || w.Build == w.Version || w.Outdated || w.TurnID != turn || w.TurnStartedAt == nil || w.IdleSince != nil || w.DaemonPID != os.Getpid() || w.DaemonVersion != server.Version {
		t.Fatalf("worker %+v", w)
	}
	if w.StartedAt == nil || time.Since(*w.StartedAt).Abs() > time.Minute {
		t.Fatalf("the worker started at %v", w.StartedAt)
	}

	// A daemon of another build takes the worker over in the middle of the turn.
	f.stop()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(f.bin, later, later); err != nil {
		t.Fatal(err)
	}
	f.start()
	watch()
	if next := get(id); next.PID != w.PID || next.State != protocol.WorkerRunning || next.TurnID != turn || !next.Outdated {
		t.Fatalf("worker after the restart %+v", next)
	}
	f.release("go-steps")
	heard("the end of the turn", isIdle)
	if w := get(id); w.IdleSince == nil || w.TurnID != "" {
		t.Fatalf("idle worker %+v", w)
	}
	idleSince := *get(id).IdleSince
	f.restart()
	watch()
	if w := get(id); w.State != protocol.WorkerIdle || w.IdleSince == nil || w.IdleSince.Sub(idleSince).Abs() > 2*time.Second {
		t.Fatalf("the next daemon forgot since when the worker is idle: %+v, was %v", w, idleSince)
	}

	if err := syscall.Kill(w.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	heard("the end of the worker", func(w *protocol.AgentWorker) bool { return w == nil })
	if st, err := f.cl.AgentWorker(f.ctx, id); err != nil || st.Worker != nil {
		t.Fatalf("worker after its end %+v, %v", st, err)
	}
	if _, err := f.cl.AgentWorker(f.ctx, "none"); err == nil {
		t.Fatal("an unknown agent has a worker")
	}
}
