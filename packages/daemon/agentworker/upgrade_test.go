//go:build unix && !ios && !android

package agentworker_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settle prepares the daemon for its replacement, which must not wait for the turn that runs in a worker.
func (f *fixture) settle() {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 20*time.Second)
	defer cancel()
	if err := devrelease.Settle(ctx, f.cl); err != nil {
		b, _ := f.cl.DaemonBusy(ctx)
		f.t.Fatalf("the daemon is not ready to be replaced: %v (%+v)", err, b)
	}
}

func (f *fixture) busy(what string, ok func(protocol.DaemonBusy) bool) {
	f.t.Helper()
	var b protocol.DaemonBusy
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var err error
		if b, err = f.cl.DaemonBusy(f.ctx); err != nil {
			f.t.Fatal(err)
		}
		if ok(b) {
			return
		}
	}
	f.t.Fatalf("timed out waiting for %s: %+v", what, b)
}

func detached(b protocol.DaemonBusy) bool { return !b.Busy && b.DetachedTurns == 1 }

func TestDaemonIsReplacedWhileATurnRuns(t *testing.T) {
	f := newFixture(t)
	id := f.session("steps")
	f.awaitLines(id, 3)
	f.busy("the turn to run in its worker", detached)
	f.settle()
	// A prompt sent during the hold waits for the next daemon.
	if _, err := f.cl.SendMessage(f.ctx, protocol.SendSessionMessageRequest{SessionID: id, Text: "next"}); err != nil {
		t.Fatal(err)
	}
	f.restart()
	f.busy("the next daemon to take the turn up", detached)
	f.release("go-steps")
	f.await(id, "both turns to end", func(a protocol.SessionSnapshot) bool { return idle(a) && len(f.lines(id)) == len(stepsDone)+2 })
	f.busy("the turns to end", func(b protocol.DaemonBusy) bool { return !b.Busy && b.DetachedTurns == 0 })
}

func TestScheduleRunGoesOnAcrossARestart(t *testing.T) {
	f := newFixture(t)
	sc, err := f.cl.CreateSchedule(f.ctx, protocol.Schedule{Name: "Nightly", Cron: "0 0 1 1 *", Prompt: "steps", Cwd: f.cwd, Provider: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.cl.RunScheduleOnce(f.ctx, sc.ID); err != nil {
		t.Fatal(err)
	}
	f.busy("the run's turn", detached)
	f.settle()
	f.restart()
	run := f.scheduleRun(sc.ID)
	if run.Status != protocol.ScheduleRunRunning {
		t.Fatalf("the run after the restart = %+v", run)
	}
	f.release("go-steps")
	for range 500 {
		if run = f.scheduleRun(sc.ID); run.FinishedAt != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if run.Status != protocol.ScheduleRunCompleted || run.Summary == "" {
		t.Fatalf("the finished run = %+v", run)
	}
}

func (f *fixture) scheduleRun(id string) protocol.ScheduleRun {
	f.t.Helper()
	runs, err := f.cl.ScheduleRuns(f.ctx, id, 10)
	if err != nil || len(runs) != 1 {
		f.t.Fatalf("schedule runs = %+v, %v", runs, err)
	}
	return runs[0]
}

func TestWorkflowRunGoesOnAcrossARestart(t *testing.T) {
	for name, source := range map[string]string{
		"steps": `
id: release
steps:
  - id: work
    kind: session
    provider: claude
    prompt: steps
  - id: after
    kind: shell
    command: echo done
`,
		"states": `
id: release
initial: work
states:
  work:
    kind: session
    provider: claude
    prompt: steps
    on:
      ok: after
  after:
    kind: shell
    command: echo done
    on:
      ok:
        terminal: done
`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			wf, err := f.cl.SaveWorkflow(f.ctx, protocol.WorkflowSpec{YAMLSource: source})
			if err != nil {
				t.Fatal(err)
			}
			run, err := f.cl.RunWorkflow(f.ctx, wf.ID, f.cwd, nil)
			if err != nil {
				t.Fatal(err)
			}
			f.busy("the session's turn", detached)
			f.settle()
			f.restart()
			f.release("go-steps")
			for range 500 {
				runs, err := f.cl.ListWorkflowRuns(f.ctx, wf.ID, 10)
				if err != nil || len(runs) != 1 {
					t.Fatalf("workflow runs = %+v, %v", runs, err)
				}
				if run = runs[0]; run.FinishedAt != nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if run.Status != "completed" || len(run.Steps) != 2 || run.Steps[0].Output == "" || run.Steps[1].Status != "completed" {
				t.Fatalf("the finished run = %+v", run)
			}
		})
	}
}

func TestDaemonThatCannotListenLeavesTheTurnAlone(t *testing.T) {
	f := newFixture(t)
	id := f.session("steps")
	f.awaitLines(id, 3)
	f.stop()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	for range 3 {
		if d, err := server.Start(server.Options{HomeDir: f.home, ListenAddr: ln.Addr().String(), WorkerBinary: f.bin}); err == nil {
			d.Close()
			t.Fatal("two daemons listen on one address")
		}
	}
	f.start()
	f.release("go-steps")
	a := f.await(id, "the turn to end", idle)
	f.expect(id, stepsDone...)
	if len(a.QueuedMessages) != 0 {
		t.Fatalf("queued prompts: %+v", a.QueuedMessages)
	}
}
