//go:build !js

package workflows

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRestartHoldStopsARunBetweenSteps(t *testing.T) {
	st := openStore(t)
	dir := t.TempDir()
	goOn := filepath.Join(dir, "go")
	for _, src := range []string{`
id: steps
steps:
  - id: first
    kind: shell
    command: while [ ! -e "$PWD/go" ]; do sleep 0.02; done
  - id: second
    kind: shell
    command: echo second >> "$PWD/ran"
`, `
id: states
initial: first
states:
  first:
    kind: shell
    command: while [ ! -e "$PWD/go" ]; do sleep 0.02; done
    on:
      ok: second
  second:
    kind: shell
    command: echo second >> "$PWD/ran"
    on:
      ok:
        terminal: done
`} {
		_ = os.Remove(goOn)
		_ = os.Remove(filepath.Join(dir, "ran"))
		eng, _ := newTestEngine(t, st, nil)
		parked := make(chan struct{}, 1)
		eng.OnParked(func() { parked <- struct{}{} })
		wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src})
		if err != nil {
			t.Fatal(err)
		}
		run, err := eng.Run(wf.ID, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		eng.SetRestartHold(true)
		if eng.Parked(run.ID) {
			t.Fatalf("%s: parked while its first step runs", wf.ID)
		}
		if err := os.WriteFile(goOn, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		select {
		case <-parked:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the run did not stop before its second step", wf.ID)
		}
		if !eng.Parked(run.ID) {
			t.Fatalf("%s: not reported as parked", wf.ID)
		}
		eng.Close()

		next, w := newTestEngine(t, st, nil)
		next.RecoverMachineRuns()
		next.RecoverStepRuns()
		got := w.waitFor(t, run.ID, finished)
		if ran, _ := os.ReadFile(filepath.Join(dir, "ran")); string(ran) != "second\n" || got.Error != "" || got.Steps[len(got.Steps)-1].Status != "completed" {
			t.Fatalf("%s: after the restart = %+v, ran %q", wf.ID, got, ran)
		}
	}
}

func TestRestartHoldThatEndsLetsTheRunGoOn(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: "id: one\nsteps:\n  - id: only\n    kind: shell\n    command: echo hi\n"})
	if err != nil {
		t.Fatal(err)
	}
	parked := make(chan struct{}, 2)
	eng.OnParked(func() { parked <- struct{}{} })
	eng.SetRestartHold(true)
	run, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	canceled, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	<-parked
	<-parked
	if err := eng.Cancel(canceled.ID); err != nil {
		t.Fatal(err)
	}
	if got := w.waitFor(t, canceled.ID, finished); got.Status != "canceled" {
		t.Fatalf("a parked run after its cancellation = %+v", got)
	}
	eng.SetRestartHold(false)
	if got := w.waitFor(t, run.ID, finished); got.Status != "completed" || eng.Parked(run.ID) {
		t.Fatalf("the run after the hold = %+v", got)
	}
}

func TestStepCutShortByTheDaemonFailsTheRun(t *testing.T) {
	st := openStore(t)
	eng, _ := newTestEngine(t, st, nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: "id: one\nsteps:\n  - id: a\n    kind: shell\n    command: echo hi\n  - id: b\n    kind: shell\n    command: echo hi\n"})
	if err != nil {
		t.Fatal(err)
	}
	run := protocol.WorkflowRun{ID: "wfrun-cut", WorkflowID: wf.ID, Status: "running", StartedAt: time.Now().Add(-time.Hour), Steps: []protocol.WorkflowStepRun{{StepID: "a", Kind: "shell", Status: "running"}, {StepID: "b", Kind: "shell", Status: "pending"}}}
	if err := st.SaveWorkflowRun(run); err != nil {
		t.Fatal(err)
	}
	eng.RecoverStepRuns()
	runs, err := st.ListWorkflowRuns(wf.ID, 1)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	if got := runs[0]; got.Status != "failed" || got.Error == "" || got.Steps[0].Status != "failed" || got.Steps[1].Status != "pending" {
		t.Fatalf("the run = %+v", got)
	}
}

// saveNewerRuns fills the history of a workflow with runs that started and ended after every other run.
func saveNewerRuns(t *testing.T, st *store.Store, workflowID string) {
	t.Helper()
	now := time.Now().UTC()
	for i := range 220 {
		started := now.Add(time.Duration(i) * time.Millisecond)
		if err := st.SaveWorkflowRun(protocol.WorkflowRun{ID: fmt.Sprintf("wfrun-newer-%d", i), WorkflowID: workflowID, Status: "completed", StartedAt: started, FinishedAt: &started}); err != nil {
			t.Fatal(err)
		}
	}
}

func atGate(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" }

func TestRestartTakesUpRunsOlderThanTheRecentHistory(t *testing.T) {
	for name, src := range map[string]string{
		"steps":  "id: old\nsteps:\n  - id: ask\n    kind: gate\n",
		"states": "id: old\ninitial: ask\nstates:\n  ask:\n    kind: gate\n    on:\n      approve: done\n",
	} {
		t.Run(name, func(t *testing.T) {
			st := openStore(t)
			eng, w := newTestEngine(t, st, nil)
			wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src})
			if err != nil {
				t.Fatal(err)
			}
			run, err := eng.Run(wf.ID, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			w.waitFor(t, run.ID, atGate)
			eng.Close()
			saveNewerRuns(t, st, wf.ID)

			next, w := newTestEngine(t, st, nil)
			w.waitFor(t, run.ID, atGate)
			if err := next.ResolveGate(run.ID, "approve"); err != nil {
				t.Fatal(err)
			}
			if got := w.waitFor(t, run.ID, finished); got.Status != "completed" {
				t.Fatalf("the run = %+v", got)
			}
		})
	}
}

func TestQueuedRunOlderThanTheRecentHistoryStarts(t *testing.T) {
	st := openStore(t)
	eng, w := newTestEngine(t, st, nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: "id: old\ninitial: ask\nsubject:\n  key: one\n  on_conflict: queue\nstates:\n  ask:\n    kind: gate\n    on:\n      approve: done\n"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, first.ID, atGate)
	queued, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil || queued.Status != "queued" {
		t.Fatalf("second run = %+v, %v", queued, err)
	}
	canceled, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	saveNewerRuns(t, st, wf.ID)
	if err := eng.Cancel(canceled.ID); err != nil {
		t.Errorf("cancel a queued run: %v", err)
	}
	if err := eng.ResolveGate(first.ID, "approve"); err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, queued.ID, atGate)
}

func TestRestartFailsAWaitingRunWhoseWorkflowChanged(t *testing.T) {
	st := openStore(t)
	eng, w := newTestEngine(t, st, nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: "id: grown\nsteps:\n  - id: ask\n    kind: gate\n"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, run.ID, atGate)
	if _, err := eng.Save(protocol.WorkflowSpec{YAMLSource: "id: grown\nsteps:\n  - id: first\n    kind: shell\n    command: echo hi\n  - id: ask\n    kind: gate\n"}); err != nil {
		t.Fatal(err)
	}
	eng.Close()

	_, w = newTestEngine(t, st, nil)
	if got := w.waitFor(t, run.ID, finished); got.Status != "failed" || got.Error == "" || got.PendingGate != nil || got.Steps[0].Status != "failed" {
		t.Fatalf("the run = %+v", got)
	}
}
