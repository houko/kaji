//go:build !js

package workflows

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func startSource(t *testing.T, eng *Engine, src string) protocol.WorkflowRun {
	t.Helper()
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func firstStepRunning(r protocol.WorkflowRun) bool { return r.Steps[0].Status == "running" }

func TestDelayStepWaitsAndCompletes(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	src := "id: delays\nsteps:\n  - id: all\n    kind: parallel\n    branches:\n"
	for i := range 40 {
		src += fmt.Sprintf("      - {id: wait%d, kind: delay, timeout_seconds: 1}\n", i)
	}
	run := startSource(t, eng, src)
	if got := w.waitFor(t, run.ID, finished); got.Status != "completed" {
		t.Fatalf("the run = %+v", got)
	}
}

func TestParallelBranchesReadEarlierResults(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	src, want := "id: branches\nsteps:\n  - {id: first, kind: shell, command: echo hi}\n  - id: all\n    kind: parallel\n    branches:\n", ""
	for i := range 16 {
		src += fmt.Sprintf(`      - id: b%[1]d
        kind: condition
        condition: "{{steps.first.exitCode}} == 0"
        then:
          - {id: b%[1]dx, kind: shell, command: "echo {{steps.first.output}}"}
          - {id: b%[1]dy, kind: shell, command: "echo {{steps.b%[1]dx.output}}%[1]d"}
`, i)
		want += fmt.Sprintf("b%[1]d: hi%[1]d\n", i)
	}
	src += "  - {id: last, kind: shell, command: \"echo {{steps.b3y.output}}\"}\n"
	run := startSource(t, eng, src)
	got := w.waitFor(t, run.ID, finished)
	if got.Status != "completed" || got.Steps[1].Output+"\n" != want || got.Steps[2].Output != "hi3" {
		t.Fatalf("the run = %+v", got)
	}
}

func TestShellStepEndsWithItsRun(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	// The sleep is a child of the shell and holds its output.
	steps := startSource(t, eng, "id: steps\nsteps:\n  - id: hang\n    kind: shell\n    timeout_seconds: 1\n    command: sleep 60; echo late\n")
	states := startSource(t, eng, "id: states\ninitial: hang\nstates:\n  hang:\n    kind: shell\n    timeout_seconds: 1\n    command: sleep 60; echo late\n    on:\n      ok: done\n")
	canceled := startSource(t, eng, "id: canceled\nsteps:\n  - id: hang\n    kind: shell\n    command: sleep 60; echo late\n")
	background := startSource(t, eng, "id: background\nsteps:\n  - id: serve\n    kind: shell\n    command: sleep 20 & echo started\n")
	w.waitFor(t, canceled.ID, firstStepRunning)
	if err := eng.Cancel(canceled.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		run    protocol.WorkflowRun
		status string
	}{{steps, "failed"}, {states, "failed"}, {canceled, "canceled"}, {background, "completed"}} {
		t.Run(c.run.WorkflowID, func(t *testing.T) {
			if got := w.waitFor(t, c.run.ID, finished); got.Status != c.status {
				t.Fatalf("the run = %+v, want %s", got, c.status)
			}
		})
	}
}

func TestStepCutShortByTheDaemonIsNotCanceled(t *testing.T) {
	st := openStore(t)
	eng, w := newTestEngine(t, st, nil)
	run := startSource(t, eng, "id: cut\nsteps:\n  - {id: wait, kind: delay, timeout_seconds: 60}\n")
	w.waitFor(t, run.ID, firstStepRunning)
	eng.Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		eng.mu.Lock()
		_, active := eng.active[run.ID]
		eng.mu.Unlock()
		if !active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run did not end with its engine")
		}
	}

	next, _ := newTestEngine(t, st, nil)
	next.RecoverStepRuns()
	runs, err := st.ListWorkflowRuns(run.WorkflowID, 1)
	if err != nil || len(runs) != 1 || runs[0].Status != "failed" || runs[0].Error != errRunInterrupted.Error() {
		t.Fatalf("the run = %+v, %v", runs, err)
	}
}
