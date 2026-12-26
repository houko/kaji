//go:build !js

package workflows

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// runWatcher records every run update so a wait for one run never discards another run's updates.
type runWatcher struct {
	mu      sync.Mutex
	history []protocol.WorkflowRun
	signal  chan struct{}
}

func newTestEngine(t *testing.T, st *store.Store, am *session.Manager) (*Engine, *runWatcher) {
	t.Helper()
	w := &runWatcher{signal: make(chan struct{}, 1)}
	eng := NewEngine(st, am, func(run protocol.WorkflowRun) {
		run.Steps = append([]protocol.WorkflowStepRun(nil), run.Steps...)
		w.mu.Lock()
		w.history = append(w.history, run)
		w.mu.Unlock()
		select {
		case w.signal <- struct{}{}:
		default:
		}
	})
	t.Cleanup(eng.Close)
	eng.RecoverMachineRuns()
	return eng, w
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// waitFor returns the first recorded update of runID that satisfies pred.
func (w *runWatcher) waitFor(t *testing.T, runID string, pred func(protocol.WorkflowRun) bool) protocol.WorkflowRun {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		w.mu.Lock()
		for _, u := range w.history {
			if u.ID == runID && pred(u) {
				w.mu.Unlock()
				return u
			}
		}
		w.mu.Unlock()
		select {
		case <-w.signal:
		case <-time.After(50 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for run %s", runID)
		}
	}
}

func finished(r protocol.WorkflowRun) bool { return r.FinishedAt != nil }

func TestStateMachineLoopsUntilGuardAndPublishesOutputs(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	src := `
id: fix-loop
initial: check
inputs:
  target:
    type: string
    default: build
values:
  label: "fix-${{ inputs.target }}"
states:
  check:
    kind: shell
    command: echo '{"outcome":"broken","attempt":"${{ steps.check.attempts }}"}'
    max_loops: 2
    on:
      broken: fix
      fixed: done
      max_loops_exceeded:
        terminal: failed
        reason: "gave up on ${{ values.label }}"
        outputs:
          last: "${{ steps.check.outputs.attempt }}"
  fix:
    command: echo fixed
    on:
      ok: check
`
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src})
	if err != nil {
		t.Fatal(err)
	}
	if wf.Initial != "check" || wf.States["fix"].Kind != "shell" {
		t.Fatalf("normalized spec = %+v", wf.WorkflowMachineFields)
	}
	run, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	final := w.waitFor(t, run.ID, finished)
	if final.Status != "failed" || final.TerminalReason != "gave up on fix-build" {
		t.Fatalf("status=%q reason=%q err=%q", final.Status, final.TerminalReason, final.Error)
	}
	if final.Outputs["last"] != "2" {
		t.Fatalf("terminal outputs = %+v", final.Outputs)
	}
	var trail []string
	for _, a := range final.Steps {
		trail = append(trail, a.StepID+":"+a.Outcome)
	}
	if got := strings.Join(trail, " "); got != "check:broken fix:ok check:broken fix:ok" {
		t.Fatalf("attempt trail = %s", got)
	}
	if final.LoopCounts["check"] != 2 || final.Steps[2].Attempt != 2 {
		t.Fatalf("loop counts = %+v", final.LoopCounts)
	}
}

func TestStateMachineGateRoutesByChoiceAndWhenSkips(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	src := `
id: review
initial: gate
states:
  gate:
    kind: gate
    title: "Ship ${{ inputs.version }}?"
    summary: Release summary
    recommended: ship
    choices:
      - id: ship
        label: Ship it
      - id: hold
        label: Hold
    on:
      ship: announce
      hold: cancelled
  announce:
    kind: shell
    when: "gate.choice == 'ship' && !(inputs.quiet == 'true')"
    command: 'echo "shipped ${{ inputs.version }} by ${{ gate.actor }}: ${{ gate.note }}"' 
    on:
      ok: done
      skipped: done
inputs:
  version:
    type: string
    required: true
  quiet:
    type: boolean
    default: false
`
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Run(wf.ID, "", nil); err == nil || !strings.Contains(err.Error(), "required") {
		t.Fatalf("missing required input accepted: %v", err)
	}
	run, err := eng.Run(wf.ID, t.TempDir(), map[string]string{"version": "1.4"})
	if err != nil {
		t.Fatal(err)
	}
	waiting := w.waitFor(t, run.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	g := waiting.PendingGate
	if g == nil || g.Prompt != "Ship 1.4?" || len(g.Options) != 2 || g.Options[0].Label != "Ship it" || g.Recommended != "ship" || g.Summary != "Release summary" {
		t.Fatalf("pending gate = %+v", g)
	}
	if err := eng.ResolveGateWithNote(run.ID, "launch", "", ""); err == nil {
		t.Fatal("undeclared gate choice accepted")
	}
	if err := eng.ResolveGateWithNote(run.ID, "ship it", "looks good", "reviewer"); err != nil {
		t.Fatal(err)
	}
	final := w.waitFor(t, run.ID, finished)
	if final.Status != "completed" {
		t.Fatalf("status = %q (%s)", final.Status, final.Error)
	}
	last := final.Steps[len(final.Steps)-1]
	if last.Output != "shipped 1.4 by reviewer: looks good" {
		t.Fatalf("announce output = %q", last.Output)
	}
	if final.Gate == nil || final.Gate.Choice != "ship" {
		t.Fatalf("gate result = %+v", final.Gate)
	}

	run2, err := eng.Run(wf.ID, t.TempDir(), map[string]string{"version": "1.5", "quiet": "true"})
	if err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, run2.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	if err := eng.ResolveGate(run2.ID, "ship"); err != nil {
		t.Fatal(err)
	}
	final2 := w.waitFor(t, run2.ID, finished)
	if final2.Status != "completed" || final2.Steps[len(final2.Steps)-1].Status != "skipped" {
		t.Fatalf("quiet run = %q %+v", final2.Status, final2.Steps)
	}

	run3, err := eng.Run(wf.ID, t.TempDir(), map[string]string{"version": "1.6"})
	if err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, run3.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	if err := eng.ResolveGate(run3.ID, "hold"); err != nil {
		t.Fatal(err)
	}
	if final3 := w.waitFor(t, run3.ID, finished); final3.Status != "canceled" {
		t.Fatalf("hold run status = %q", final3.Status)
	}
}

func TestStateMachineErrorOutcomeAndUnhandledFailure(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: recover
initial: build
states:
  build:
    command: "exit 3"
    on:
      error: report
  report:
    command: "echo exit=${{ steps.build.exitCode }}"
    on:
      ok:
        terminal: done
        outputs:
          summary: "${{ steps.report.output }}"
`})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	final := w.waitFor(t, run.ID, finished)
	if final.Status != "completed" || final.Outputs["summary"] != "exit=3" {
		t.Fatalf("status=%q outputs=%+v err=%q", final.Status, final.Outputs, final.Error)
	}

	wf2, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: unhandled
initial: only
states:
  only:
    command: echo '{"outcome":"surprise"}'
    on:
      ok: done
`})
	if err != nil {
		t.Fatal(err)
	}
	run2, err := eng.Run(wf2.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	final2 := w.waitFor(t, run2.ID, finished)
	if final2.Status != "failed" || !strings.Contains(final2.Error, `unhandled outcome "surprise"`) {
		t.Fatalf("status=%q err=%q", final2.Status, final2.Error)
	}
}

func TestStateMachineValidation(t *testing.T) {
	cases := map[string]string{
		"unguarded cycle": `
initial: a
states:
  a: {command: "true", on: {ok: b}}
  b: {command: "true", on: {ok: a}}
`,
		"missing target": `
initial: a
states:
  a: {command: "true", on: {ok: nowhere}}
`,
		"self max loops": `
initial: a
states:
  a: {command: "true", max_loops: 1, on: {ok: a, max_loops_exceeded: a}}
`,
		"bad policy": `
initial: a
subject: {key: x, on_conflict: merge}
states:
  a: {command: "true", on: {ok: done}}
`,
		"linear kind": `
initial: a
states:
  a: {kind: parallel, on: {ok: done}}
`,
		"missing initial": `
states:
  a: {command: "true", on: {ok: b}}
  b: {command: "true", on: {ok: done}}
`,
	}
	for name, src := range cases {
		if _, err := ParseYAML(src); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A guarded cycle and Paseo's "steps" mapping spelling are accepted.
	wf, err := ParseYAML(`
initial: a
steps:
  a: {command: "true", max_loops: 3, on: {ok: b, max_loops_exceeded: failed}}
  b: {command: "true", on: {ok: a}}
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(wf.States) != 2 || len(wf.Steps) != 0 {
		t.Fatalf("steps mapping not read as states: %+v", wf)
	}
	if wf.States["a"].On["max_loops_exceeded"].Terminal != protocol.WorkflowTerminalFailed {
		t.Fatalf("terminal shorthand = %+v", wf.States["a"].On)
	}
}

func TestSubjectConflictPolicies(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	save := func(id, policy string) protocol.WorkflowSpec {
		wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: ` + id + `
initial: wait
subject:
  key: "pr-${{ inputs.pr }}"
  on_conflict: ` + policy + `
states:
  wait:
    kind: gate
    on:
      approve: done
      reject: failed
`})
		if err != nil {
			t.Fatal(err)
		}
		return wf
	}
	vars := func() map[string]string { return map[string]string{"pr": "7"} }

	ignore := save("subj-ignore", "ignore")
	first, err := eng.Run(ignore.ID, "", vars())
	if err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, first.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	dup, err := eng.Run(ignore.ID, "", vars())
	if err != nil {
		t.Fatal(err)
	}
	if dup.ID != first.ID || dup.SubjectKey != "pr-7" {
		t.Fatalf("ignore started a second run: %s vs %s", dup.ID, first.ID)
	}

	queue := save("subj-queue", "queue")
	active, err := eng.Run(queue.ID, "", vars())
	if err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, active.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	queued, err := eng.Run(queue.ID, "", vars())
	if err != nil {
		t.Fatal(err)
	}
	if queued.Status != "queued" {
		t.Fatalf("queued status = %q", queued.Status)
	}
	if err := eng.ResolveGate(active.ID, "approve"); err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, queued.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	if err := eng.Cancel(queued.ID); err != nil {
		t.Fatal(err)
	}
	if final := w.waitFor(t, queued.ID, finished); final.Status != "canceled" {
		t.Fatalf("canceled queued run = %q", final.Status)
	}

	replace := save("subj-replace", "cancel_previous")
	old, err := eng.Run(replace.ID, "", vars())
	if err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, old.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	fresh, err := eng.Run(replace.ID, "", vars())
	if err != nil {
		t.Fatal(err)
	}
	if final := w.waitFor(t, old.ID, finished); final.Status != "canceled" {
		t.Fatalf("previous run = %q", final.Status)
	}
	w.waitFor(t, fresh.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
}

func TestStateMachineResumesGateAndSleepAfterRestart(t *testing.T) {
	st := openStore(t)
	eng, w := newTestEngine(t, st, nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: durable
initial: approve
states:
  approve:
    kind: gate
    on:
      approve: nap
  nap:
    kind: sleep
    duration: 1s
    on:
      ok: finish
  finish:
    command: "echo resumed after ${{ steps.approve.outcome }}"
    on:
      ok: done
`})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, run.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	eng.Close()

	eng2, w2 := newTestEngine(t, st, nil)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := eng2.ResolveGate(run.ID, "approve"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("recovered run never re-registered its gate")
		}
		time.Sleep(20 * time.Millisecond)
	}
	w2.waitFor(t, run.ID, func(r protocol.WorkflowRun) bool { return r.WakeAt != nil })
	eng2.Close()

	eng3, w3 := newTestEngine(t, st, nil)
	final := w3.waitFor(t, run.ID, finished)
	if final.Status != "completed" {
		t.Fatalf("status = %q (%s)", final.Status, final.Error)
	}
	if out := final.Steps[len(final.Steps)-1].Output; out != "resumed after approve" {
		t.Fatalf("final output = %q", out)
	}
	if n := len(final.Steps); n != 3 {
		t.Fatalf("attempts = %d, want one per state", n)
	}
	_ = eng3
}

func TestDispatchHookStartsMatchingWorkflows(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: on-finish
trigger: "hook:session.finished"
steps:
  - id: note
    command: "echo ${{ event.name }} ${{ event.sessionId }}"
`})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Save(protocol.WorkflowSpec{YAMLSource: "id: other\ntrigger: hook:worktree.created\nsteps:\n  - command: echo no\n"}); err != nil {
		t.Fatal(err)
	}
	runs := eng.DispatchHook("Session.Finished", t.TempDir(), map[string]string{"sessionId": "se-1"})
	if len(runs) != 1 || runs[0].WorkflowID != wf.ID {
		t.Fatalf("dispatched runs = %+v", runs)
	}
	final := w.waitFor(t, runs[0].ID, finished)
	if final.Steps[0].Output != "Session.Finished se-1" {
		t.Fatalf("hook output = %q", final.Steps[0].Output)
	}
}

func TestSessionStateReportsOutcomeFromJSON(t *testing.T) {
	st := openStore(t)
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	eng, w := newTestEngine(t, st, am)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: session-state
initial: ask
states:
  ask:
    provider: demo
    title: "Review ${{ inputs.topic }}"
    prompt: "Review ${{ inputs.topic }}"
    auto_archive: true
    on:
      "*": done
`})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.Run(wf.ID, t.TempDir(), map[string]string{"topic": "auth"})
	if err != nil {
		t.Fatal(err)
	}
	final := w.waitFor(t, run.ID, finished)
	if final.Status != "completed" {
		t.Fatalf("status = %q (%s)", final.Status, final.Error)
	}
	a := final.Steps[0]
	if a.SessionID == "" || a.Outcome != protocol.WorkflowOutcomeOK {
		t.Fatalf("session attempt = %+v", a)
	}
	snap, ok := am.Get(a.SessionID)
	if !ok || snap.Labels[LabelWorkflowRun] != run.ID || snap.Title != "Review auth" || !snap.Archived {
		t.Fatalf("session snapshot = %+v", snap)
	}
}

func TestExtractJSONObjectAndSessionPrompt(t *testing.T) {
	cases := map[string]string{
		`{"outcome":"approved"}`: "approved",
		"Looks fine.\n```json\n{\"outcome\": \"changes\", \"notes\": {\"a\": 1}}\n```\n": "changes",
		`Result: {"outcome":"pass","n":{"x":2}} trailing`:                                "pass",
		"no json here": protocol.WorkflowOutcomeOK,
	}
	for in, want := range cases {
		if got := outcomeOf(extractJSONObject(in)); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
	step := protocol.WorkflowStep{}
	step.On = map[string]protocol.WorkflowTransition{"approved": {Terminal: "done"}, "changes": {Next: "fix"}, "error": {Terminal: "failed"}}
	step.Outputs = []string{"summary"}
	got := sessionPrompt("Review it", step)
	if !strings.Contains(got, `"approved", "changes"`) || !strings.Contains(got, `"summary"`) || strings.Contains(got, `"error"`) {
		t.Fatalf("prompt = %q", got)
	}
	if sessionPrompt("plain", protocol.WorkflowStep{}) != "plain" {
		t.Fatal("prompt changed without outcomes")
	}
}

func TestExpressions(t *testing.T) {
	c := &evalContext{
		vars:     map[string]string{"branch": "main", "n": "3"},
		values:   map[string]string{"v": "x"},
		stepOut:  map[string]map[string]any{"a": {"list": []any{"p", "q"}, "ok": true}},
		outcomes: map[string]string{"a": "pass"},
	}
	for expr, want := range map[string]bool{
		"inputs.n == 3":                            true,
		"steps.a.outcome == 'pass' && values.v":    true,
		"!steps.a.outputs.ok":                      false,
		"steps.missing.outcome ?? 'none'":          true,
		"(inputs.branch != 'main') || inputs.none": false,
	} {
		got, err := evalCondition(expr, c)
		if err != nil || got != want {
			t.Errorf("%s = %v, %v", expr, got, err)
		}
	}
	if got := renderTemplate("{{branch}}/${{ steps.a.outputs.list.1 }}/${{ steps.a.outputs.list }}", c); got != `main/q/["p","q"]` {
		t.Fatalf("render = %q", got)
	}
	if ok, _ := evalCondition("{{ inputs.n }} == 3", c); !ok {
		t.Fatal("legacy interpolated condition failed")
	}
}

func TestCanceledQueuedRunIsSkippedWhenSubjectFrees(t *testing.T) {
	st := openStore(t)
	eng, w := newTestEngine(t, st, nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: subj-queue-cancel
initial: wait
subject:
  key: "pr-${{ inputs.pr }}"
  on_conflict: queue
states:
  wait:
    kind: gate
    on:
      approve: done
`})
	if err != nil {
		t.Fatal(err)
	}
	vars := func() map[string]string { return map[string]string{"pr": "9"} }
	active, err := eng.Run(wf.ID, "", vars())
	if err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, active.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	dropped, err := eng.Run(wf.ID, "", vars())
	if err != nil {
		t.Fatal(err)
	}
	// Distinct StartedAt so the oldest-first pick is deterministic.
	time.Sleep(5 * time.Millisecond)
	kept, err := eng.Run(wf.ID, "", vars())
	if err != nil {
		t.Fatal(err)
	}
	if dropped.Status != "queued" || kept.Status != "queued" {
		t.Fatalf("statuses = %q, %q", dropped.Status, kept.Status)
	}
	if err := eng.Cancel(dropped.ID); err != nil {
		t.Fatal(err)
	}
	if err := eng.Cancel(dropped.ID); err == nil {
		t.Fatal("canceling an already canceled queued run succeeded")
	}
	if err := eng.ResolveGate(active.ID, "approve"); err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, kept.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	if r, ok, err := st.GetWorkflowRun(dropped.ID); err != nil || !ok || r.Status != "canceled" {
		t.Fatalf("canceled queued run = %+v", r)
	}
}

func TestRecoveredWorktreeAttemptWaitsForCreator(t *testing.T) {
	st := openStore(t)
	eng := NewEngine(st, nil, nil)
	t.Cleanup(eng.Close)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: wt-recover
initial: work
states:
  work:
    prompt: "do it"
    target:
      worktree:
        mode: branch-off
        new_branch: feature
    on:
      ok: done
`})
	if err != nil {
		t.Fatal(err)
	}
	// A run the daemon stopped while preparing the worktree: the attempt started but no session was created yet.
	started := time.Now().UTC()
	if err := st.SaveWorkflowRun(protocol.WorkflowRun{
		ID: "wfrun-wtrecov", WorkflowID: wf.ID, Name: wf.Name, Status: "running", Cwd: t.TempDir(), StartedAt: started,
		Steps:                    []protocol.WorkflowStepRun{{StepID: "work", Name: "work", Kind: "session", Status: "running", StartedAt: started, WorkflowAttemptFields: protocol.WorkflowAttemptFields{Attempt: 1}}},
		WorkflowMachineRunFields: protocol.WorkflowMachineRunFields{CurrentState: "work", LoopCounts: map[string]int{"work": 1}},
	}); err != nil {
		t.Fatal(err)
	}
	// Constructing an engine must not resume the run before the owner wires the worktree creator.
	eng2 := NewEngine(st, nil, nil)
	t.Cleanup(eng2.Close)
	time.Sleep(100 * time.Millisecond)
	if r, ok, err := st.GetWorkflowRun("wfrun-wtrecov"); err != nil || !ok || r.Status != "running" || len(r.Steps) != 1 {
		t.Fatalf("run resumed before RecoverMachineRuns: %+v", r)
	}
}

func TestPullRequestTargetAsksForTheChangeRequest(t *testing.T) {
	eng := NewEngine(openStore(t), nil, nil)
	t.Cleanup(eng.Close)
	var got protocol.WorktreeCreateRequest
	eng.SetWorktreeCreator(func(_ context.Context, req protocol.WorktreeCreateRequest) (string, error) {
		got = req
		return "/wt", nil
	})
	prepare := func(number string) error {
		_, err := eng.prepareWorktree(t.Context(), "/repo", protocol.WorkflowWorktreeTarget{Mode: "checkout-pr", PRNumber: number}, eng.machineContext(&protocol.WorkflowRun{}))
		return err
	}
	if err := prepare("#12"); err != nil {
		t.Fatal(err)
	}
	// Named as a change request, the checkout of a fork is told apart from a branch of the repository.
	if got.RepoRoot != "/repo" || got.Branch != "kaji-pr-12" || got.Action != protocol.WorktreeActionCheckout || got.CheckoutSource == nil || got.CheckoutSource.Number != 12 {
		t.Fatalf("request = %+v", got)
	}
	for _, bad := range []string{"", "0", "-3", "main"} {
		if err := prepare(bad); err == nil {
			t.Fatalf("pull request %q was accepted", bad)
		}
	}
}

func TestStepWhoseSessionIsStoppedFails(t *testing.T) {
	st := openStore(t)
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	eng, w := newTestEngine(t, st, am)
	for name, source := range map[string]string{
		"steps": `
id: stopped-steps
steps:
  - id: work
    kind: session
    provider: demo
    prompt: "hang forever"
  - id: after
    kind: shell
    command: echo after
`,
		"states": `
id: stopped-states
initial: work
states:
  work:
    provider: demo
    prompt: "hang forever"
    auto_archive: true
    on:
      ok: after
  after:
    command: echo after
    on:
      ok: done
`,
	} {
		t.Run(name, func(t *testing.T) {
			wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: source})
			if err != nil {
				t.Fatal(err)
			}
			run, err := eng.Run(wf.ID, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			id := w.waitFor(t, run.ID, func(r protocol.WorkflowRun) bool { return len(r.Steps) > 0 && r.Steps[0].SessionID != "" }).Steps[0].SessionID
			if err := am.Abort(id); err != nil {
				t.Fatal(err)
			}
			final := w.waitFor(t, run.ID, finished)
			if final.Status != "failed" || final.Steps[0].Status != "failed" || !strings.Contains(final.Error, "the session was stopped") {
				t.Fatalf("run = %+v", final)
			}
			if slices.ContainsFunc(final.Steps, func(s protocol.WorkflowStepRun) bool { return s.StepID == "after" && s.Status != "pending" }) {
				t.Fatalf("the run went on: %+v", final.Steps)
			}
			if snap, ok := am.Get(id); !ok || snap.Archived {
				t.Fatalf("the stopped session was archived: %+v", snap)
			}
		})
	}
}

// TestDeletedWorkflowEndsItsQueuedRuns covers the runs a client shows while their workflow is deleted: each one must reach an end, and none may queue up afterwards.
func TestDeletedWorkflowEndsItsQueuedRuns(t *testing.T) {
	st := openStore(t)
	eng, w := newTestEngine(t, st, nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: subj-queue-delete
initial: wait
subject:
  key: "pr-${{ inputs.pr }}"
  on_conflict: queue
states:
  wait:
    kind: gate
    on:
      approve: done
`})
	if err != nil {
		t.Fatal(err)
	}
	vars := func() map[string]string { return map[string]string{"pr": "11"} }
	active, err := eng.Run(wf.ID, "", vars())
	if err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, active.ID, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	queued, err := eng.Run(wf.ID, "", vars())
	if err != nil || queued.Status != "queued" {
		t.Fatalf("queued run = %+v, %v", queued, err)
	}
	if err := eng.Delete(wf.ID); err != nil {
		t.Fatal(err)
	}
	if final := w.waitFor(t, queued.ID, finished); final.Status != "canceled" {
		t.Errorf("queued run of the deleted workflow = %q", final.Status)
	}
	// What Run goes on with when the workflow is deleted right after it was read.
	if late, err := eng.startMachineRun(wf, "", vars()); err == nil {
		t.Errorf("a run queued up for the deleted workflow: %+v", late)
	}
	if err := eng.ResolveGate(active.ID, "approve"); err != nil {
		t.Fatal(err)
	}
	if final := w.waitFor(t, active.ID, finished); final.Status != "completed" {
		t.Errorf("run that waited at its gate = %q", final.Status)
	}
	if runs, err := st.ListWorkflowRuns(wf.ID, 10); err != nil || len(runs) != 0 {
		t.Errorf("runs left: %+v, %v", runs, err)
	}
}
