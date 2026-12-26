//go:build !js

package chat

import (
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AgentWorker checks that a session's chat shows the worker that runs it and follows it. The demo agent runs in the daemon, so the worker here is made up; package agentworker tests what a daemon reports about real ones.
func AgentWorker(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", WorkerBinary: exe})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	app.Press("id:chat-more")
	app.WaitFor("id:chat-more-worker >> text:None", 5*time.Second)
	apply := func(w *protocol.AgentWorker) {
		app.Post(func() {
			st.ApplyAgentWorker(protocol.AgentWorkerStatus{SessionID: st.SelectedSessionID.GetUntracked(), Worker: w})
		})
	}
	// Half a minute past the whole value, since the app's clock may be a moment behind this one.
	started, turn := time.Now().Add(-2*time.Hour-30*time.Second), time.Now().Add(-3*time.Minute-30*time.Second)
	w := protocol.AgentWorker{PID: 4711, Version: "0.1.1.4", State: protocol.WorkerRunning, StartedAt: &started, TurnID: "turn-7", TurnStartedAt: &turn, Outdated: true, DaemonPID: 42, DaemonVersion: "0.1.1.5"}
	apply(&w)
	app.WaitFor("id:chat-more-worker >> text:Working · v0.1.1.4", 3*time.Second)
	app.Press("id:chat-more-worker")
	app.WaitFor("id:session-worker-dialog", 3*time.Second)
	app.WaitFor("id:worker-state >> text:Working", 3*time.Second)
	app.WaitFor("id:worker-turn >> text:/^turn-7 · 3m/", 3*time.Second)
	app.WaitFor("id:worker-version >> text:v0.1.1.4", 3*time.Second)
	app.WaitFor("id:worker-process >> text:/^PID 4711 · up 2h/", 3*time.Second)
	app.WaitFor("id:worker-daemon >> text:v0.1.1.5 · PID 42", 3*time.Second)
	app.WaitFor("text:The daemon runs another build.", 3*time.Second)
	app.Settle()
	app.Screenshot("session-worker")

	// The open dialog follows the worker.
	idle := time.Now().Add(-5 * time.Second)
	next := w
	next.State, next.TurnID, next.TurnStartedAt, next.IdleSince = protocol.WorkerIdle, "", nil, &idle
	apply(&next)
	app.WaitFor("id:worker-state >> text:/^Idle · /", 3*time.Second)
	app.WaitFor("id:worker-turn >> text:—", 3*time.Second)
	apply(nil)
	app.WaitFor("text:No worker runs for this session.", 3*time.Second)
	app.WaitForGone("id:worker-state", 3*time.Second)
}
