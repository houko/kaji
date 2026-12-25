package sessioncmd

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestInspectDescribesTheWorker(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	started, turn, idle := now.Add(-time.Hour), now.Add(-90*time.Second), now.Add(-5*time.Second)
	text := func(w *protocol.AgentWorker) map[string]string {
		out := map[string]string{}
		for _, r := range workerRows(w, now) {
			out[r[0]] = r[1]
		}
		return out
	}
	w := protocol.AgentWorker{PID: 7, Version: "0.1.1.4", Build: "0.1.1.4+a.b", Outdated: true, State: protocol.WorkerRunning, StartedAt: &started, TurnID: "turn-1", TurnStartedAt: &turn, DaemonPID: 9, DaemonVersion: "0.1.1.5"}
	got := text(&w)
	for key, want := range map[string]string{
		"Worker": "running for 1m30s", "Worker turn": "turn-1", "Worker process": "PID 7, started 2026-01-02T02:04:05Z",
		"Worker build": "0.1.1.4+a.b (the next turn starts a worker of the daemon's build)", "Worker daemon": "0.1.1.5, PID 9",
	} {
		if got[key] != want {
			t.Errorf("%s: %q, want %q", key, got[key], want)
		}
	}
	w = protocol.AgentWorker{PID: 7, State: protocol.WorkerIdle, IdleSince: &idle}
	if got := text(&w); got["Worker"] != "idle for 5s" || got["Worker turn"] != "-" && got["Worker turn"] != "—" {
		t.Errorf("idle worker: %v", got)
	}
	if got := text(nil); got["Worker"] != "none; a turn starts one" {
		t.Errorf("no worker: %v", got)
	}
}
